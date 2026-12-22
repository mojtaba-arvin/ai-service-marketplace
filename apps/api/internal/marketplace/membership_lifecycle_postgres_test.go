package marketplace

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type identityMembershipFixture struct {
	pool *pgxpool.Pool
	store *Store
	actor Actor
	targetID string
}

func newIdentityMembershipFixture(t *testing.T) identityMembershipFixture {
	t.Helper()
	pool, store, _, _, _ := supportEscalationPostgresFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	managerID := newTestIdentity(t, ctx, pool)
	targetID := newTestIdentity(t, ctx, pool)
	tenantID := "identity-membership-" + newTestID(t)
	if _, err := pool.Exec(ctx, "INSERT INTO identity_memberships(id,identity_id,tenant_id,role) VALUES($1,$2,$3,'operator')", newTestID(t), managerID, tenantID); err != nil {
		t.Fatal(err)
	}
	actor := Actor{SubjectID: managerID, TenantID: tenantID, Role: RoleOperator}
	if err := ensureTestOperatorGrants(ctx, pool, actor, ActionIdentityMembershipManage); err != nil {
		t.Fatal(err)
	}
	return identityMembershipFixture{pool: pool, store: store, actor: actor, targetID: targetID}
}

func TestIdentityMembershipLifecycleTransitionsAndIdempotencyPostgres(t *testing.T) {
	fixture := newIdentityMembershipFixture(t)
	ctx := context.Background()
	store, actor, target := fixture.store, fixture.actor, fixture.targetID

	created, err := store.GrantIdentityMembership(ctx, actor, target, RoleCustomer, 0, "grant-customer-1", "approved customer access")
	if err != nil || created.Status != "active" || created.Version != 1 {
		t.Fatalf("grant: result=%+v err=%v", created, err)
	}
	replayed, err := store.GrantIdentityMembership(ctx, actor, target, RoleCustomer, 0, "grant-customer-1", "approved customer access")
	if err != nil || replayed.ID != created.ID || replayed.Version != created.Version {
		t.Fatalf("same-key replay: result=%+v err=%v", replayed, err)
	}
	if _, err = store.GrantIdentityMembership(ctx, actor, target, RoleCustomer, 0, "grant-customer-1", "different reason"); !errors.Is(err, ErrMembershipIdempotencyConflict) {
		t.Fatalf("changed same-key request must conflict: %v", err)
	}
	if _, err = store.SuspendIdentityMembership(ctx, actor, created.ID, 1, "suspend-1", "temporary access pause"); err != nil {
		t.Fatalf("suspend: %v", err)
	}
	suspended, err := readMembershipByIDTxForTest(ctx, fixture.pool, actor.TenantID, created.ID)
	if err != nil || suspended.Status != "suspended" || suspended.Version != 2 {
		t.Fatalf("suspended state: %+v err=%v", suspended, err)
	}
	suspendedActor:=Actor{SubjectID:target,TenantID:actor.TenantID,Role:RoleCustomer}
	suspendedTx,beginErr:=fixture.pool.Begin(ctx)
	if beginErr!=nil { t.Fatal(beginErr) }
	if authErr:=authorizeMembershipTx(ctx,suspendedTx,suspendedActor,RoleCustomer);!errors.Is(authErr,ErrForbidden) {
		_ = suspendedTx.Rollback(ctx)
		t.Fatalf("suspended membership must deny transaction-scoped order authorization: %v",authErr)
	}
	if rollbackErr:=suspendedTx.Rollback(ctx);rollbackErr!=nil { t.Fatal(rollbackErr) }
	if _, err = store.ReactivateIdentityMembership(ctx, actor, created.ID, 2, "reactivate-1", "access restored"); err != nil {
		t.Fatalf("reactivate: %v", err)
	}
	if _, err = store.RevokeIdentityMembership(ctx, actor, created.ID, 3, "revoke-1", "membership ended"); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, err = store.ResolveActor(ctx, target, actor.TenantID, RoleCustomer); !errors.Is(err, ErrMembershipNotFound) {
		t.Fatalf("revoked membership must not resolve: %v", err)
	}
	regranted, err := store.GrantIdentityMembership(ctx, actor, target, RoleCustomer, 4, "grant-customer-2", "explicit regrant")
	if err != nil || regranted.Status != "active" || regranted.Version != 5 || regranted.ID != created.ID {
		t.Fatalf("regrant must reactivate the durable row: %+v err=%v", regranted, err)
	}
	changed, err := store.ChangeIdentityMembershipRole(ctx, actor, created.ID, RoleProfessional, 5, 0, "change-role-1", "professional role approved")
	if err != nil || changed.Role != RoleProfessional || changed.Status != "active" || changed.Version != 1 {
		t.Fatalf("change role: %+v err=%v", changed, err)
	}
	old, err := readMembershipByIDTxForTest(ctx, fixture.pool, actor.TenantID, created.ID)
	if err != nil || old.Status != "revoked" || old.Version != 6 {
		t.Fatalf("old role must remain historically revoked: %+v err=%v", old, err)
	}
	if _, err = store.ResolveActor(ctx, target, actor.TenantID, RoleCustomer); !errors.Is(err, ErrMembershipNotFound) {
		t.Fatalf("old role must not resolve after role change: %v", err)
	}
	if _, err = store.ResolveActor(ctx, target, actor.TenantID, RoleProfessional); err != nil {
		t.Fatalf("new role should resolve: %v", err)
	}
	var events int
	if err = fixture.pool.QueryRow(ctx, "SELECT count(*) FROM identity_membership_events WHERE identity_id=$1 AND tenant_id=$2", target, actor.TenantID).Scan(&events); err != nil || events != 7 {
		t.Fatalf("expected seven immutable transition events, got %d err=%v", events, err)
	}
}

func readMembershipByIDTxForTest(ctx context.Context, pool *pgxpool.Pool, tenantID, membershipID string) (IdentityMembershipRecord, error) {
	return scanIdentityMembership(pool.QueryRow(ctx, identityMembershipSelect+"WHERE tenant_id=$1 AND id=$2", tenantID, membershipID))
}

func TestIdentityMembershipLifecycleRejectsPrivilegeEscalationAndAuditFailurePostgres(t *testing.T) {
	fixture := newIdentityMembershipFixture(t)
	ctx := context.Background()
	if _, err := fixture.store.GrantIdentityMembership(ctx, fixture.actor, fixture.actor.SubjectID, RoleCustomer, 0, "self-grant", "self"); !errors.Is(err, ErrMembershipSelfTarget) {
		t.Fatalf("self grant must fail: %v", err)
	}
	if _, err := fixture.store.GrantIdentityMembership(ctx, fixture.actor, fixture.targetID, RoleOperator, 0, "operator-grant", "elevate"); !errors.Is(err, ErrMembershipOperatorRoleProtected) {
		t.Fatalf("tenant manager must not grant operator membership: %v", err)
	}
	roleOnlyID := newTestIdentity(t, ctx, fixture.pool)
	if _, err := fixture.pool.Exec(ctx, "INSERT INTO identity_memberships(id,identity_id,tenant_id,role) VALUES($1,$2,$3,'operator')", newTestID(t), roleOnlyID, fixture.actor.TenantID); err != nil {
		t.Fatal(err)
	}
	roleOnly := Actor{SubjectID: roleOnlyID, TenantID: fixture.actor.TenantID, Role: RoleOperator}
	if _, err := fixture.store.ListIdentityMemberships(ctx, roleOnly); !errors.Is(err, ErrForbidden) {
		t.Fatalf("role-only operator must not manage memberships: %v", err)
	}

	if _, err := fixture.pool.Exec(ctx, `
		CREATE FUNCTION fail_identity_membership_audit_for_test() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.reason = 'force audit failure' THEN
				RAISE EXCEPTION 'injected audit failure';
			END IF;
			RETURN NEW;
		END $$;
		CREATE TRIGGER fail_identity_membership_audit_for_test
		BEFORE INSERT ON identity_membership_events
		FOR EACH ROW EXECUTE FUNCTION fail_identity_membership_audit_for_test();
	`); err != nil {
		t.Fatal(err)
	}
	target := newTestIdentity(t, ctx, fixture.pool)
	if _, err := fixture.store.GrantIdentityMembership(ctx, fixture.actor, target, RoleCustomer, 0, "audit-failure", "force audit failure"); err == nil {
		t.Fatal("grant must fail when append-only audit insert fails")
	}
	var memberships, commands int
	if err := fixture.pool.QueryRow(ctx, "SELECT count(*) FROM identity_memberships WHERE identity_id=$1 AND tenant_id=$2 AND role='customer'", target, fixture.actor.TenantID).Scan(&memberships); err != nil {
		t.Fatal(err)
	}
	if err := fixture.pool.QueryRow(ctx, "SELECT count(*) FROM identity_membership_commands WHERE actor_identity_id=$1 AND idempotency_key='audit-failure'", fixture.actor.SubjectID).Scan(&commands); err != nil {
		t.Fatal(err)
	}
	if memberships != 0 || commands != 0 {
		t.Fatalf("failed audit must roll back membership and command; memberships=%d commands=%d", memberships, commands)
	}
}

func TestIdentityMembershipGrantConcurrentReplayAndRevocationLockPostgres(t *testing.T) {
	fixture := newIdentityMembershipFixture(t)
	ctx := context.Background()
	const workers = 4
	var wg sync.WaitGroup
	results := make(chan IdentityMembershipRecord, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			item, err := fixture.store.GrantIdentityMembership(ctx, fixture.actor, fixture.targetID, RoleCustomer, 0, "concurrent-grant", "concurrent onboarding")
			results <- item
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	var id string
	for item := range results {
		if id == "" { id = item.ID }
		if item.ID == "" || item.ID != id { t.Fatalf("concurrent replay returned different membership IDs: %q vs %q", id, item.ID) }
	}
	for err := range errs {
		if err != nil { t.Fatalf("concurrent idempotent grant failed: %v", err) }
	}
	membership, err := fixture.store.ListIdentityMemberships(ctx, fixture.actor)
	if err != nil { t.Fatal(err) }
	var targetRecord IdentityMembershipRecord
	for _, item := range membership { if item.IdentityID == fixture.targetID && item.Role == RoleCustomer { targetRecord = item } }
	if targetRecord.ID != id || targetRecord.Version != 1 { t.Fatalf("concurrent grant did not create exactly one durable row: %+v", targetRecord) }

	protectedActor := Actor{SubjectID: fixture.targetID, TenantID: fixture.actor.TenantID, Role: RoleCustomer}
	lockTx, err := fixture.pool.Begin(ctx)
	if err != nil { t.Fatal(err) }
	if err = requireActiveMembershipTx(ctx, lockTx, protectedActor); err != nil { t.Fatal(err) }
	transitionDone := make(chan error, 1)
	go func() {
		_, transitionErr := fixture.store.SuspendIdentityMembership(ctx, fixture.actor, targetRecord.ID, 1, "suspend-after-protected", "serialize after in-flight operation")
		transitionDone <- transitionErr
	}()
	select {
	case err = <-transitionDone:
		_ = lockTx.Rollback(ctx)
		t.Fatalf("membership transition bypassed protected operation's FOR SHARE lock: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if err = lockTx.Commit(ctx); err != nil { t.Fatal(err) }
	select {
	case err = <-transitionDone:
		if err != nil { t.Fatalf("suspend after protected operation: %v", err) }
	case <-time.After(5 * time.Second):
		t.Fatal(fmt.Errorf("membership transition did not resume after protected transaction committed"))
	}
	if _, err = fixture.store.ResolveActor(ctx, protectedActor.SubjectID, protectedActor.TenantID, protectedActor.Role); !errors.Is(err, ErrMembershipNotFound) {
		t.Fatalf("revoked/suspended membership must immediately stop resolving: %v", err)
	}
}
