package marketplace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestProfessionalTrackingSupportGrantActionIsNarrowlyGrantable(t *testing.T) {
	if !validOperatorGrantAction(ActionProfessionalTrackingSupportGrant) {
		t.Fatal("professional tracking support grant must be an allowlisted operator action")
	}
	if validOperatorGrantAction(Action("professional_tracking:support:read")) {
		t.Fatal("unregistered tracking action must remain denied")
	}
}

func TestOperatorPermissionGrantLifecycleAndRevocationLockPostgres(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer adminPool.Close()

	schema := "operator_permissions_test_" + fmt.Sprint(time.Now().UnixNano())
	if _, err = adminPool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	}()

	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	for _, name := range []string{
		"001_walking_skeleton.sql", "002_identity.sql",
		"022_identity_memberships.sql", "031_operator_action_grants.sql",
		"032_operator_permission_event_integrity.sql",
		"041_operator_audit_read_grant.sql", "052_identity_membership_lifecycle.sql", "062_immutable_order_audit_outbox.sql",
	} {
		raw, readErr := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if _, err = execMigrationScript(ctx, pool, raw); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}

	adminID := newTestIdentity(t, ctx, pool)
	targetID := newTestIdentity(t, ctx, pool)
	outsiderID := newTestIdentity(t, ctx, pool)
	tenantID := "operator-permissions-" + newTestID(t)
	for _, identityID := range []string{adminID, targetID} {
		if _, err = pool.Exec(ctx, `
			INSERT INTO identity_memberships(id,identity_id,tenant_id,role)
			VALUES($1,$2,$3,'operator')
		`, "membership-"+identityID, identityID, tenantID); err != nil {
			t.Fatal(err)
		}
	}

	bootstrapGrantID := "bootstrap-manage-" + newTestID(t)
	if _, err = pool.Exec(ctx, `
		INSERT INTO operator_action_grants
			(id,identity_id,tenant_id,action,granted_by_kind,grant_reason)
		VALUES($1,$2,$3,'operator:permissions:manage','system_bootstrap','Initial permission administrator')
	`, bootstrapGrantID, adminID, tenantID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `
		INSERT INTO operator_permission_events
			(grant_id,tenant_id,identity_id,action,event_type,actor_kind,reason,after_state)
		VALUES($1,$2,$3,'operator:permissions:manage','granted','system_bootstrap',
			'Initial permission administrator','{"active":true}'::jsonb)
	`, bootstrapGrantID, tenantID, adminID); err != nil {
		t.Fatal(err)
	}

	store := &Store{DB: pool}
	administrator := Actor{SubjectID: adminID, TenantID: tenantID, Role: RoleOperator}
	target := Actor{SubjectID: targetID, TenantID: tenantID, Role: RoleOperator}
	outsider := Actor{SubjectID: outsiderID, TenantID: tenantID, Role: RoleOperator}

	checkAuthorization := func(actor Actor, resource Resource, action Action) error {
		checkTx, beginErr := pool.Begin(ctx)
		if beginErr != nil {
			return beginErr
		}
		checkErr := authorizeOperatorTx(ctx, checkTx, actor, resource, action)
		_ = checkTx.Rollback(ctx)
		return checkErr
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = authorizeOperatorTx(ctx, tx, administrator, Resource{TenantID: tenantID}, ActionOperatorPermissionsManage); err != nil {
		t.Fatalf("explicit management grant should authorize: %v", err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = authorizeOperatorTx(ctx, tx, administrator, Resource{TenantID: tenantID}, ActionOrderRead); !errors.Is(err, ErrForbidden) {
		t.Fatalf("missing action grant should deny: %v", err)
	}
	_ = tx.Rollback(ctx)
	if err = checkAuthorization(administrator, Resource{TenantID: "other-tenant"}, ActionOperatorPermissionsManage); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-tenant authorization should deny: %v", err)
	}
	if err = checkAuthorization(outsider, Resource{TenantID: tenantID}, ActionOperatorPermissionsManage); !errors.Is(err, ErrForbidden) {
		t.Fatalf("missing operator membership and grant should deny: %v", err)
	}
	if err = checkAuthorization(administrator, Resource{TenantID: tenantID}, Action("root")); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unknown action should deny: %v", err)
	}

	if _, err = store.GrantOperatorAction(ctx, administrator, tenantID, adminID, ActionOrderRead, "self grant"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("self-grant should deny: %v", err)
	}
	if _, err = store.GrantOperatorAction(ctx, administrator, tenantID, outsiderID, ActionOrderRead, "target is not an operator"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("grant to non-operator membership should deny: %v", err)
	}
	if _, err = store.GrantOperatorAction(ctx, administrator, "other-tenant", targetID, ActionOrderRead, "cross tenant"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-tenant grant should deny: %v", err)
	}

	grant, err := store.GrantOperatorAction(ctx, administrator, tenantID, targetID, ActionOrderRead, "Read operational orders")
	if err != nil {
		t.Fatalf("grant target action: %v", err)
	}
	if grant.ID == "" || grant.IdentityID != targetID || grant.Action != ActionOrderRead {
		t.Fatalf("unexpected grant result: %+v", grant)
	}
	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = authorizeOperatorTx(ctx, tx, target, Resource{TenantID: tenantID}, ActionOrderRead); err != nil {
		t.Fatalf("target's explicit grant should authorize: %v", err)
	}
	if err = authorizeOperatorTx(ctx, tx, target, Resource{TenantID: tenantID}, ActionOrderAssign); !errors.Is(err, ErrForbidden) {
		t.Fatalf("action isolation should deny ungranted action: %v", err)
	}

	// The protected operation's FOR SHARE lock must prevent a concurrent
	// revocation from taking FOR UPDATE until that transaction completes.
	lockTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = authorizeOperatorTx(ctx, lockTx, target, Resource{TenantID: tenantID}, ActionOrderRead); err != nil {
		t.Fatal(err)
	}
	probeTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var lockedID string
	err = probeTx.QueryRow(ctx, `
		SELECT id FROM operator_action_grants WHERE id=$1 FOR UPDATE NOWAIT
	`, grant.ID).Scan(&lockedID)
	if err == nil {
		_ = probeTx.Rollback(ctx)
		_ = lockTx.Rollback(ctx)
		t.Fatal("revocation lock unexpectedly bypassed the in-flight protected operation")
	}
	_ = probeTx.Rollback(ctx)
	if err = lockTx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	if _, err = store.RevokeOperatorAction(ctx, administrator, tenantID, bootstrapGrantID, "self revoke management"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("self-revocation of permission management should deny: %v", err)
	}
	revoked, err := store.RevokeOperatorAction(ctx, administrator, tenantID, grant.ID, "Access no longer required")
	if err != nil {
		t.Fatalf("revoke grant: %v", err)
	}
	if revoked.RevokedAt == nil || revoked.RevokedByID == nil || *revoked.RevokedByID != adminID {
		t.Fatalf("revocation metadata missing: %+v", revoked)
	}
	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = authorizeOperatorTx(ctx, tx, target, Resource{TenantID: tenantID}, ActionOrderRead); !errors.Is(err, ErrForbidden) {
		t.Fatalf("revoked grant should deny: %v", err)
	}
	_ = tx.Rollback(ctx)

	var events int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM operator_permission_events WHERE grant_id=$1", grant.ID).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events != 2 {
		t.Fatalf("grant and revoke must each append one event; got %d", events)
	}
	var grantedReason,revokedReason,grantAfter,revokedBefore,revokedAfter string
	if err=pool.QueryRow(ctx,`SELECT reason,after_state::text FROM operator_permission_events WHERE grant_id=$1 AND event_type='granted'`,grant.ID).Scan(&grantedReason,&grantAfter);err!=nil { t.Fatal(err) }
	if err=pool.QueryRow(ctx,`SELECT reason,before_state::text,after_state::text FROM operator_permission_events WHERE grant_id=$1 AND event_type='revoked'`,grant.ID).Scan(&revokedReason,&revokedBefore,&revokedAfter);err!=nil { t.Fatal(err) }
	if grantedReason!="Read operational orders" || revokedReason!="Access no longer required" ||
		!strings.Contains(grantAfter,`"active": true`) || !strings.Contains(revokedBefore,`"active": true`) ||
		!strings.Contains(revokedAfter,`"active": false`) {
		t.Fatalf("permission audit before/after evidence is inconsistent: grant=%q %s revoke=%q %s %s",grantedReason,grantAfter,revokedReason,revokedBefore,revokedAfter)
	}
	if _, err = pool.Exec(ctx, "UPDATE operator_permission_events SET reason='tampered' WHERE grant_id=$1", grant.ID); err == nil {
		t.Fatal("permission event UPDATE unexpectedly succeeded")
	}
	if _, err = pool.Exec(ctx, "DELETE FROM operator_permission_events WHERE grant_id=$1", grant.ID); err == nil {
		t.Fatal("permission event DELETE unexpectedly succeeded")
	}
	if _, err = pool.Exec(ctx, "TRUNCATE operator_permission_events"); err == nil {
		t.Fatal("permission event TRUNCATE unexpectedly succeeded")
	}


	// ADMIN-003 receives only the explicit read-only action; grant/revoke still
	// uses the existing permission-manager authority and appends exact tuple evidence.
	auditGrant, err := store.GrantOperatorAction(ctx, administrator, tenantID, targetID, ActionOperatorAuditRead, "Read operational audit")
	if err != nil {
		t.Fatalf("grant audit-read action: %v", err)
	}
	auditTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = authorizeOperatorTx(ctx, auditTx, target, Resource{TenantID: tenantID}, ActionOperatorAuditRead); err != nil {
		t.Fatalf("explicit same-tenant audit-read grant should authorize: %v", err)
	}
	if err = authorizeOperatorTx(ctx, auditTx, target, Resource{TenantID: "other-tenant"}, ActionOperatorAuditRead); !errors.Is(err, ErrForbidden) {
		t.Fatalf("audit-read must not cross tenant boundary: %v", err)
	}
	if err = auditTx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = store.RevokeOperatorAction(ctx, administrator, tenantID, auditGrant.ID, "Audit access no longer required"); err != nil {
		t.Fatalf("revoke audit-read action: %v", err)
	}
	if err = checkAuthorization(target, Resource{TenantID: tenantID}, ActionOperatorAuditRead); !errors.Is(err, ErrForbidden) {
		t.Fatalf("revoked audit-read grant must deny: %v", err)
	}
	var auditEvents int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM operator_permission_events
		WHERE grant_id=$1 AND tenant_id=$2 AND identity_id=$3 AND action='operator:audit:read'`,
		auditGrant.ID, tenantID, targetID).Scan(&auditEvents); err != nil {
		t.Fatal(err)
	}
	if auditEvents != 2 {
		t.Fatalf("audit-read grant/revoke must append two exact-tuple events; got %d", auditEvents)
	}
}


func TestGrowthContentActionsAreSeparateExplicitGrantablePermissions(t *testing.T) {
	for _,action:=range []Action{ActionGrowthContentAuthor,ActionGrowthContentReview,ActionGrowthContentPublish} {
		if !validOperatorGrantAction(action) { t.Fatalf("%s must be explicitly grantable",action) }
	}
	if validOperatorGrantAction(Action("growth:content:*")) { t.Fatal("wildcard growth permissions must not be grantable") }
	if ActionGrowthContentAuthor==ActionGrowthContentReview || ActionGrowthContentReview==ActionGrowthContentPublish || ActionGrowthContentAuthor==ActionGrowthContentPublish {
		t.Fatal("author, reviewer and publisher permissions must remain distinct")
	}
}

func TestOperatorAuditReadGrantIsExplicitAndPurePolicyRemainsDenyByDefault(t *testing.T) {
	if !validOperatorGrantAction(ActionOperatorAuditRead) {
		t.Fatal("operator:audit:read must be an explicit grantable action")
	}
	if validOperatorGrantAction(Action("operator:audit:*")) {
		t.Fatal("wildcard audit permissions must not be grantable")
	}
	if err := Authorize(
		Actor{SubjectID: "operator-1", TenantID: "tenant-1", Role: RoleOperator},
		Resource{TenantID: "tenant-1"},
		ActionOperatorAuditRead,
	); !errors.Is(err, ErrForbidden) {
		t.Fatalf("pure operator policy must remain deny-by-default without a persisted grant: %v", err)
	}
}


func TestFinanceRuleGrantActionsAreExplicit(t *testing.T) {
	for _, action := range []Action{
		ActionFinanceRulesRead,
		ActionFinanceRulesAuthor,
		ActionFinanceRulesApprove,
		ActionFinanceRulesPublish,
		ActionFinanceRulesRetire,
	} {
		if !validOperatorGrantAction(action) {
			t.Fatalf("finance rule action %q must be explicitly grantable", action)
		}
	}
	for _, action := range []Action{
		Action("finance:*"),
		Action("finance:rules:*"),
		Action("finance:rules:delete"),
	} {
		if validOperatorGrantAction(action) {
			t.Fatalf("unregistered finance action %q must not be grantable", action)
		}
	}
}


func TestB2BCredentialManagementActionIsExplicitlyGrantable(t *testing.T) {
    if _,ok:=operatorGrantableActions[ActionB2BIntegrationCredentialsManage];!ok {
        t.Fatal("B2B credential management action must be explicitly grantable")
    }
}

func TestTrustCredentialActionsAreExplicitlyGrantable(t *testing.T) {
	for _, action := range []Action{ActionTrustCredentialReview, ActionTrustEvidenceManage} {
		if !validOperatorGrantAction(action) {
			t.Fatalf("trust action %q must be explicitly grantable", action)
		}
	}
}


func TestOrderChatSupportGrantActionIsExplicitlyGrantable(t *testing.T) {
	if !validOperatorGrantAction(ActionOrderChatSupportGrant) {
		t.Fatal("order_chat:support:grant must be an explicit operator action")
	}
	if validOperatorGrantAction(Action("order_chat:support:*")) {
		t.Fatal("wildcard order chat support actions must not be grantable")
	}
}
