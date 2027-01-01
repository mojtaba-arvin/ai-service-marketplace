package marketplace

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSupportAgentGrantLifecycleRequiresManagerAndAudits(t *testing.T) {
	pool, store, _, targetID, _ := supportEscalationPostgresFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	managerID := newTestIdentity(t, ctx, pool)
	manager := Actor{SubjectID: managerID, TenantID: "support-tenant-test", Role: RoleOperator}
	// Use the fixture's tenant rather than a client-selected tenant.
	var tenant string
	if err := pool.QueryRow(ctx, `SELECT tenant_id FROM support_agents WHERE identity_id=$1`, targetID).Scan(&tenant); err != nil { t.Fatal(err) }
	manager.TenantID = tenant
	if err := ensureTestOperatorGrants(ctx, pool, manager, ActionOperatorPermissionsManage); err != nil { t.Fatal(err) }

	grant, err := store.GrantSupportAgentAction(ctx, manager, targetID, ActionSupportEscalationManage, "authorize escalation policy management")
	if err != nil { t.Fatalf("grant: %v", err) }
	teamGrant, err := store.GrantSupportAgentAction(ctx, manager, targetID, ActionSupportTeamManage, "authorize support team administration")
	if err != nil || teamGrant.Action != ActionSupportTeamManage { t.Fatalf("team manager action grant: %#v err=%v", teamGrant, err) }
	if grant.TenantID != tenant || grant.IdentityID != targetID || grant.Action != ActionSupportEscalationManage || grant.GrantedByIdentityID != managerID {
		t.Fatalf("unexpected grant: %#v", grant)
	}

	if _, err = store.GrantSupportAgentAction(ctx, manager, targetID, ActionSupportEscalationManage, "duplicate"); !errors.Is(err, ErrSupportAgentGrantExists) {
		t.Fatalf("duplicate active grant should conflict, got %v", err)
	}
	if _, err = store.GrantSupportAgentAction(ctx, manager, targetID, Action("support:*"), "wildcard"); !errors.Is(err, ErrSupportAgentGrantInput) {
		t.Fatalf("unknown/wildcard action should be rejected, got %v", err)
	}
	if _, err = store.GrantSupportAgentAction(ctx, manager, managerID, ActionSupportCaseRead, "self grant"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("self grant should be denied, got %v", err)
	}

	grants, err := store.ListSupportAgentActionGrants(ctx, manager)
	if err != nil { t.Fatalf("list grants: %v", err) }
	found := false
	for _, item := range grants { if item.ID == grant.ID { found = true } }
	if !found { t.Fatalf("grant history omitted new grant: %#v", grants) }

	revoked, err := store.RevokeSupportAgentAction(ctx, manager, grant.ID, "remove escalation policy authority")
	if err != nil { t.Fatalf("revoke: %v", err) }
	if revoked.RevokedAt == nil || revoked.RevokedByIdentityID == nil || *revoked.RevokedByIdentityID != managerID || revoked.RevokeReason == "" {
		t.Fatalf("revocation evidence missing: %#v", revoked)
	}
	if _, err = store.RevokeSupportAgentAction(ctx, manager, grant.ID, "repeat revoke"); !errors.Is(err, ErrSupportAgentGrantNotFound) {
		t.Fatalf("second revocation should be not found, got %v", err)
	}
	var events int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM support_agent_permission_events WHERE grant_id=$1`, grant.ID).Scan(&events); err != nil { t.Fatal(err) }
	if events != 2 { t.Fatalf("expected grant+revoke audit events, got %d", events) }
}

func TestSupportAgentGrantManagementFailsClosedForRoleOnlyAndInactiveTargets(t *testing.T) {
	pool, store, _, targetID, _ := supportEscalationPostgresFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var tenant string
	if err := pool.QueryRow(ctx, `SELECT tenant_id FROM support_agents WHERE identity_id=$1`, targetID).Scan(&tenant); err != nil { t.Fatal(err) }

	roleOnlyID := newTestIdentity(t, ctx, pool)
	roleOnly := Actor{SubjectID: roleOnlyID, TenantID: tenant, Role: RoleOperator}
	if _, err := pool.Exec(ctx, `INSERT INTO identity_memberships(id,identity_id,tenant_id,role) VALUES($1,$2,$3,'operator')`, newTestID(t), roleOnlyID, tenant); err != nil { t.Fatal(err) }
	if _, err := store.GrantSupportAgentAction(ctx, roleOnly, targetID, ActionSupportCaseRead, "role only"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("operator role without manager grant must be denied, got %v", err)
	}

	managerID := newTestIdentity(t, ctx, pool)
	manager := Actor{SubjectID: managerID, TenantID: tenant, Role: RoleOperator}
	if err := ensureTestOperatorGrants(ctx, pool, manager, ActionOperatorPermissionsManage); err != nil { t.Fatal(err) }
	if _, err := pool.Exec(ctx, `UPDATE support_agents SET active=false WHERE tenant_id=$1 AND identity_id=$2`, tenant, targetID); err != nil { t.Fatal(err) }
	if _, err := store.GrantSupportAgentAction(ctx, manager, targetID, ActionSupportCaseRead, "inactive target"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("inactive target must be denied, got %v", err)
	}
}

func TestSupportAgentGrantRevocationSerializesWithProtectedSupportOperation(t *testing.T) {
	pool, store, _, targetID, _ := supportEscalationPostgresFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var tenant string
	if err := pool.QueryRow(ctx, `SELECT tenant_id FROM support_agents WHERE identity_id=$1`, targetID).Scan(&tenant); err != nil { t.Fatal(err) }

	managerID := newTestIdentity(t, ctx, pool)
	manager := Actor{SubjectID: managerID, TenantID: tenant, Role: RoleOperator}
	if err := ensureTestOperatorGrants(ctx, pool, manager, ActionOperatorPermissionsManage); err != nil { t.Fatal(err) }
	grant, err := store.GrantSupportAgentAction(ctx, manager, targetID, ActionSupportCaseRead, "temporary support read")
	if err != nil { t.Fatal(err) }

	tx, err := pool.Begin(ctx)
	if err != nil { t.Fatal(err) }
	if err = authorizeSupportEscalationTx(ctx, tx, tenant, targetID, ActionSupportCaseRead); err != nil { _ = tx.Rollback(ctx); t.Fatal(err) }

	done := make(chan error, 1)
	go func() { _, revokeErr := store.RevokeSupportAgentAction(ctx, manager, grant.ID, "revoke after active read"); done <- revokeErr }()
	select {
	case err = <-done:
		_ = tx.Rollback(ctx)
		t.Fatalf("revocation passed an in-flight protected operation: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	if err = tx.Commit(ctx); err != nil { t.Fatal(err) }
	select {
	case err = <-done:
		if err != nil { t.Fatalf("revocation after protected transaction committed: %v", err) }
	case <-time.After(5 * time.Second):
		t.Fatal("revocation did not finish after protected operation released its lock")
	}
}

func TestOrderChatSupportActionsAreExplicitlyGrantable(t *testing.T) {
	for _, action := range []Action{ActionSupportOrderChatRead, ActionSupportOrderChatSend} {
		if _, ok := supportAgentGrantableActions[action]; !ok {
			t.Fatalf("support order chat action %q must be explicitly grantable", action)
		}
	}
	if _, ok := supportAgentGrantableActions[Action("support:order_chat:*")]; ok {
		t.Fatal("wildcard support order chat action must not be grantable")
	}
}
