package marketplace

import (
	"encoding/json"
	"strings"
	"testing"
)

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

func TestOrderLifecycleAllowsDisputeFromDocumentedStates(t *testing.T) {
	for _, state := range orderLifecycleDisputableStates {
		for _, role := range []Role{RoleCustomer, RoleOperator, Role("system")} {
			if !canTransitionOrderLifecycle(state, OrderLifecycleDisputed, role) {
				t.Errorf("expected %s -> DISPUTED for role %s", state, role)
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
		{OrderLifecycleRequested, OrderLifecycleDisputed, RoleProfessional},
		{OrderLifecycleResolved, OrderLifecycleDisputed, RoleOperator},
	} {
		if canTransitionOrderLifecycle(tc.from, tc.to, tc.role) {
			t.Errorf("unexpected transition %s -> %s for role %s", tc.from, tc.to, tc.role)
		}
	}
}

func TestOrderLifecycleInternalStateIsNotPublicJSON(t *testing.T) {
	payload, err := json.Marshal(Order{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(payload), "internal_state") || strings.Contains(string(payload), "lifecycle_state") {
		t.Fatalf("internal lifecycle state leaked into public Order JSON: %s", payload)
	}
}
