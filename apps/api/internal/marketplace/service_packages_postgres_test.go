package marketplace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func applyServicePackageTestMigrations(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	for _, name := range []string{
		"001_walking_skeleton.sql",
		"002_identity.sql",
		"004_catalog.sql",
		"005_pricing.sql",
		"007_market_config.sql",
		"008_catalog_localization.sql",
		"066_price_package_subscriptions.sql",
		"067_service_package_menu_identity_guard.sql",
	} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if _, err = execMigrationScript(ctx, pool, raw); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
}

func unusedServicePackageTestMarket(t *testing.T, ctx context.Context, pool *pgxpool.Pool) string {
	t.Helper()
	for first := byte('A'); first <= 'Z'; first++ {
		for second := byte('A'); second <= 'Z'; second++ {
			candidate := string([]byte{first, second})
			var exists bool
			if err := pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM markets WHERE code=$1)", candidate).Scan(&exists); err != nil {
				t.Fatal(err)
			}
			if !exists {
				return candidate
			}
		}
	}
	t.Fatal("no unused two-letter market code")
	return ""
}

func insertServicePackageTestIdentity(t *testing.T, ctx context.Context, pool *pgxpool.Pool, id, tenantID string, role Role) {
	t.Helper()
	phone := fmt.Sprintf("+1%014d", time.Now().UnixNano()%100000000000000)
	if _, err := pool.Exec(ctx, "INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)", id, phone); err != nil {
		t.Fatalf("insert identity %s: %v", id, err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO identity_memberships(id,identity_id,tenant_id,role,status)
		VALUES($1,$2,$3,$4,'active')
	`, "membership-"+id, id, tenantID, string(role)); err != nil {
		t.Fatalf("insert membership %s: %v", id, err)
	}
}

func TestServicePackageAndSubscriptionLifecyclePostgres(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	applyServicePackageTestMigrations(t, ctx, pool)
	seedID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	operator := Actor{SubjectID: "package-operator-" + seedID, TenantID: platformTenantID, Role: RoleOperator}
	if _, err = pool.Exec(ctx, "INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)",
		operator.SubjectID, fmt.Sprintf("+1%014d", time.Now().UnixNano()%100000000000000)); err != nil {
		t.Fatal(err)
	}
	if err = ensureTestOperatorGrants(ctx, pool, operator, ActionCatalogManage); err != nil {
		t.Fatal(err)
	}
	customerID := "package-customer-" + seedID
	otherCustomerID := "package-other-customer-" + seedID
	otherTenantCustomerID := "package-other-tenant-customer-" + seedID
	tenantID := "package-tenant-" + seedID
	otherTenantID := "package-other-tenant-" + seedID
	insertServicePackageTestIdentity(t, ctx, pool, customerID, tenantID, RoleCustomer)
	insertServicePackageTestIdentity(t, ctx, pool, otherCustomerID, tenantID, RoleCustomer)
	insertServicePackageTestIdentity(t, ctx, pool, otherTenantCustomerID, otherTenantID, RoleCustomer)
	customer := Actor{SubjectID: customerID, TenantID: tenantID, Role: RoleCustomer}
	otherCustomer := Actor{SubjectID: otherCustomerID, TenantID: tenantID, Role: RoleCustomer}
	otherTenantCustomer := Actor{SubjectID: otherTenantCustomerID, TenantID: otherTenantID, Role: RoleCustomer}

	marketCode := unusedServicePackageTestMarket(t, ctx, pool)
	categoryID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	menuID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	priceVersionID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `
		INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled)
		VALUES($1,'en','USD','UTC','package-test-v1',true)
	`, marketCode); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "INSERT INTO market_locales(market_code,locale,is_default) VALUES($1,'en',true)", marketCode); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `
		INSERT INTO service_categories(id,slug,display_name,enabled)
		VALUES($1,$2,'Package test category',true)
	`, categoryID, "package-test-"+seedID[:8]); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `
		INSERT INTO market_category_visibility(market_code,category_id,visible)
		VALUES($1,$2,true)
	`, marketCode, categoryID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `
		INSERT INTO service_price_menus(id,category_id,service_code)
		VALUES($1,$2,'home-cleaning')
	`, menuID, categoryID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `
		INSERT INTO service_price_versions(id,menu_id,version_no,amount_minor,currency)
		VALUES($1,$2,1,4500,'USD')
	`, priceVersionID, menuID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "UPDATE service_price_menus SET active_version_id=$2 WHERE id=$1", menuID, priceVersionID); err != nil {
		t.Fatal(err)
	}
	store := &Store{DB: pool}
	unauthorizedOperatorID := "package-unauthorized-operator-" + seedID
	if _, err = pool.Exec(ctx, "INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)", unauthorizedOperatorID, fmt.Sprintf("+1%014d", (time.Now().UnixNano()+1)%100000000000000)); err != nil { t.Fatal(err) }
	unauthorizedOperator := Actor{SubjectID: unauthorizedOperatorID, TenantID: platformTenantID, Role: RoleOperator}
	if _, err = store.CreateServicePackage(ctx, unauthorizedOperator, marketCode, menuID, "unauthorized-create"); err == nil {
		t.Fatal("operator without catalog grant must not create packages")
	}
	pkg, err := store.CreateServicePackage(ctx, operator, marketCode, menuID, "package-create-1")
	if err != nil {
		t.Fatalf("create package: %v", err)
	}
	if pkg.CategoryID != categoryID || pkg.ServiceCode != "home-cleaning" {
		t.Fatalf("package scope was not derived from its price menu: %#v", pkg)
	}
	packageReplay, err := store.CreateServicePackage(ctx, operator, marketCode, menuID, "package-create-1")
	if err != nil || packageReplay.ID != pkg.ID { t.Fatalf("package create replay: %#v %v", packageReplay, err) }
	if _, err = store.CreateServicePackage(ctx, operator, marketCode, menuID+"-changed", "package-create-1"); !errors.Is(err, ErrServicePackageIdempotencyConflict) {
		t.Fatalf("package create key with changed request must conflict: %v", err)
	}
	entitlements := []ServicePackageEntitlement{
		{Code: "cleaning-visits", Quantity: 2, Unit: "visit"},
		{Code: "priority-support", Quantity: 1, Unit: "case", Limit: int64Ptr(1)},
	}
	draft, err := store.CreateServicePackageVersionDraft(ctx, operator, pkg.ID, priceVersionID, "package-create-1", "month", 1, entitlements)
	if err != nil {
		t.Fatalf("create package draft: %v", err)
	}
	if draft.Status != "draft" || draft.VersionNo != 1 || draft.AmountMinor != 4500 || draft.Currency != "USD" {
		t.Fatalf("unexpected package draft: %#v", draft)
	}
	draftReplay, err := store.CreateServicePackageVersionDraft(ctx, operator, pkg.ID, priceVersionID, "package-create-1", "month", 1, entitlements)
	if err != nil || draftReplay.ID != draft.ID { t.Fatalf("package version create replay: %#v %v", draftReplay, err) }
	if _, err = store.CreateServicePackageVersionDraft(ctx, operator, pkg.ID, priceVersionID, "package-create-1", "month", 2, entitlements); !errors.Is(err, ErrServicePackageIdempotencyConflict) {
		t.Fatalf("package version create key with changed request must conflict: %v", err)
	}
	entitlements[0].Quantity = 3
	draft, err = store.UpdateServicePackageVersionDraft(ctx, operator, draft.ID, priceVersionID, "update-1", "month", 1, entitlements)
	if err != nil {
		t.Fatalf("update package draft: %v", err)
	}
	updatedReplay, err := store.UpdateServicePackageVersionDraft(ctx, operator, draft.ID, priceVersionID, "update-1", "month", 1, entitlements)
	if err != nil || updatedReplay.ID != draft.ID { t.Fatalf("package draft update replay: %#v %v", updatedReplay, err) }
	if _, err = store.UpdateServicePackageVersionDraft(ctx, operator, draft.ID, priceVersionID, "update-1", "month", 2, entitlements); !errors.Is(err, ErrServicePackageIdempotencyConflict) {
		t.Fatalf("package draft update key with changed request must conflict: %v", err)
	}
	if _, err = pool.Exec(ctx, "UPDATE markets SET currency='EUR' WHERE code=$1", marketCode); err != nil {
		t.Fatal(err)
	}
	if _, err = store.PublishServicePackageVersion(ctx, operator, draft.ID, "publish-currency-mismatch"); !errors.Is(err, ErrPriceUnavailable) {
		t.Fatalf("publication must reject a market currency mismatch: %v", err)
	}
	if _, err = pool.Exec(ctx, "UPDATE markets SET currency='USD' WHERE code=$1", marketCode); err != nil {
		t.Fatal(err)
	}
	published, err := store.PublishServicePackageVersion(ctx, operator, draft.ID, "publish-1")
	if err != nil {
		t.Fatalf("publish package version: %v", err)
	}
	if published.Status != "published" || published.PublishedAt == nil || published.Entitlements[0].Quantity != 3 {
		t.Fatalf("published package version did not freeze the final draft: %#v", published)
	}
	publishedReplay, err := store.PublishServicePackageVersion(ctx, operator, draft.ID, "publish-1")
	if err != nil || publishedReplay.ID != published.ID || publishedReplay.Status != "published" { t.Fatalf("package publish replay: %#v %v", publishedReplay, err) }
	if _, err = store.UpdateServicePackageVersionDraft(ctx, operator, published.ID, priceVersionID, "published-update", "month", 1, entitlements); !errors.Is(err, ErrServicePackageVersionConflict) {
		t.Fatalf("published version must not be editable: %v", err)
	}
	if _, err = pool.Exec(ctx, "UPDATE service_package_versions SET amount_minor=1 WHERE id=$1", published.ID); err == nil {
		t.Fatal("database must reject mutation of a published package version")
	}
	if _, err = pool.Exec(ctx, "DELETE FROM service_package_versions WHERE id=$1", published.ID); err == nil {
		t.Fatal("database must reject deletion of a published package version")
	}
	directVersionID, err := newID()
	if err != nil { t.Fatal(err) }
	if _, err = pool.Exec(ctx, `
		INSERT INTO service_package_versions(id,package_id,version_no,price_version_id,amount_minor,currency,
			billing_interval_unit,billing_interval_count,entitlements,content_sha256,status,created_by_identity_id,
			published_by_identity_id,published_at)
		VALUES($1,$2,99,$3,4500,'USD','month',1,'[]'::jsonb,$4,'published',$5,$5,now())
	`, directVersionID, pkg.ID, priceVersionID, make([]byte, 32), operator.SubjectID); err == nil {
		t.Fatal("database must reject direct insertion of a published package version")
	}

	for _, invalidState := range []string{"active", "paused"} {
		_, err = pool.Exec(ctx, `
			INSERT INTO service_subscriptions(id,tenant_id,customer_identity_id,package_version_id,state,approval_expires_at)
			VALUES($1,$2,$3,$4,$5,now()+interval '1 hour')
		`, "invalid-initial-"+invalidState+"-"+seedID, tenantID, customerID, published.ID, invalidState)
		if err == nil {
			t.Fatalf("direct INSERT with initial state %q must be rejected", invalidState)
		}
	}

	var concurrentDrafts [2]ServicePackageVersion
var concurrentDraftErrors [2]error
var draftWG sync.WaitGroup
for i := range concurrentDrafts {
		draftWG.Add(1)
		go func(i int) {
			defer draftWG.Done()
			concurrentDrafts[i], concurrentDraftErrors[i] = store.CreateServicePackageVersionDraft(ctx, operator, pkg.ID, priceVersionID, fmt.Sprintf("concurrent-draft-%d", i), "month", 1, entitlements)
		}(i)
	}
	draftWG.Wait()
	for i, draftErr := range concurrentDraftErrors { if draftErr != nil { t.Fatalf("concurrent package draft %d: %v", i, draftErr) } }
	if concurrentDrafts[0].VersionNo == concurrentDrafts[1].VersionNo { t.Fatalf("concurrent drafts reused version number: %#v", concurrentDrafts) }
	var concurrentPublished [2]ServicePackageVersion
	var concurrentPublishErrors [2]error
	var publishWG sync.WaitGroup
	for i := range concurrentDrafts {
		publishWG.Add(1)
		go func(i int) {
			defer publishWG.Done()
			concurrentPublished[i], concurrentPublishErrors[i] = store.PublishServicePackageVersion(ctx, operator, concurrentDrafts[i].ID, fmt.Sprintf("concurrent-publish-%d", i))
		}(i)
	}
	publishWG.Wait()
	for i, publishErr := range concurrentPublishErrors {
		if publishErr != nil || concurrentPublished[i].Status != "published" { t.Fatalf("concurrent package publish %d: %#v %v", i, concurrentPublished[i], publishErr) }
	}

expiresAt := time.Now().UTC().Add(time.Hour)
	enrolled, err := store.EnrollServicePackage(ctx, customer, published.ID, "enroll-1", expiresAt)
	if err != nil || enrolled.Replayed || enrolled.Subscription.State != "pending_approval" {
		t.Fatalf("enroll package: %#v %v", enrolled, err)
	}
	if enrolled.Subscription.AmountMinor != 4500 || enrolled.Subscription.Currency != "USD" || enrolled.Subscription.PriceVersionID != priceVersionID {
		t.Fatalf("subscription snapshot lost exact price version or minor units: %#v", enrolled.Subscription)
	}
	if _, err = store.ApproveServiceSubscription(ctx, otherTenantCustomer, enrolled.Subscription.ID, enrolled.Subscription.SnapshotSHA256, "cross-tenant-approve"); !errors.Is(err, ErrServiceSubscriptionNotFound) {
		t.Fatalf("cross-tenant approval must be hidden: %v", err)
	}
	if _, err = store.PauseServiceSubscription(ctx, otherTenantCustomer, enrolled.Subscription.ID, "cross-tenant-pause", "unauthorized"); !errors.Is(err, ErrServiceSubscriptionNotFound) {
		t.Fatalf("cross-tenant pause must be hidden: %v", err)
	}
	if _, err = store.CancelServiceSubscription(ctx, otherTenantCustomer, enrolled.Subscription.ID, "cross-tenant-cancel", "unauthorized"); !errors.Is(err, ErrServiceSubscriptionNotFound) {
		t.Fatalf("cross-tenant cancel must be hidden: %v", err)
	}
	if _, err = store.PauseServiceSubscription(ctx, otherTenantCustomer, enrolled.Subscription.ID, "cross-tenant-pause", "unauthorized"); !errors.Is(err, ErrServiceSubscriptionNotFound) {
		t.Fatalf("cross-tenant pause must be hidden: %v", err)
	}
	if _, err = store.CancelServiceSubscription(ctx, otherTenantCustomer, enrolled.Subscription.ID, "cross-tenant-cancel", "unauthorized"); !errors.Is(err, ErrServiceSubscriptionNotFound) {
		t.Fatalf("cross-tenant cancel must be hidden: %v", err)
	}
	if _, err = store.ListActiveServiceSubscriptionEntitlements(ctx, otherTenantCustomer, enrolled.Subscription.ID); !errors.Is(err, ErrServiceSubscriptionNotFound) {
		t.Fatalf("cross-tenant entitlement lookup must be hidden: %v", err)
	}
	replay, err := store.EnrollServicePackage(ctx, customer, published.ID, "enroll-1", expiresAt)
	if err != nil || !replay.Replayed || replay.Subscription.ID != enrolled.Subscription.ID {
		t.Fatalf("enrollment replay: %#v %v", replay, err)
	}
	changedExpiry := expiresAt.Add(time.Minute)
	if _, err = store.EnrollServicePackage(ctx, customer, published.ID, "enroll-1", changedExpiry); !errors.Is(err, ErrServiceSubscriptionIdempotencyConflict) {
		t.Fatalf("same enrollment key with changed approval window must conflict: %v", err)
	}
	if _, err = store.ApproveServiceSubscription(ctx, otherCustomer, enrolled.Subscription.ID, enrolled.Subscription.SnapshotSHA256, "approve-other"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("another customer must not approve the subscription: %v", err)
	}
	if _, err = store.ApproveServiceSubscription(ctx, customer, enrolled.Subscription.ID, "00", "approve-wrong"); !errors.Is(err, ErrServiceSubscriptionSnapshotConflict) {
		t.Fatalf("approval must bind to the exact presented snapshot: %v", err)
	}

	var approvalResults [2]ServiceSubscriptionCommandResult
	var approvalErrors [2]error
	var wg sync.WaitGroup
	for i := range approvalResults {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			approvalResults[i], approvalErrors[i] = store.ApproveServiceSubscription(
				ctx, customer, enrolled.Subscription.ID, enrolled.Subscription.SnapshotSHA256, "approve-1",
			)
		}(i)
	}
	wg.Wait()
	for i, approvalErr := range approvalErrors {
		if approvalErr != nil || approvalResults[i].Subscription.State != "active" {
			t.Fatalf("concurrent approval %d: %#v %v", i, approvalResults[i], approvalErr)
		}
	}
	if approvalResults[0].Subscription.ID != approvalResults[1].Subscription.ID {
		t.Fatalf("concurrent approval replay returned different subscriptions: %#v", approvalResults)
	}
	var approvalCount, transitionCount int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM service_subscription_approvals WHERE subscription_id=$1", enrolled.Subscription.ID).Scan(&approvalCount); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM service_subscription_transitions WHERE subscription_id=$1", enrolled.Subscription.ID).Scan(&transitionCount); err != nil {
		t.Fatal(err)
	}
	if approvalCount != 1 || transitionCount != 1 {
		t.Fatalf("approval and transition must be appended exactly once; approvals=%d transitions=%d", approvalCount, transitionCount)
	}
	entitlementResult, err := store.ListActiveServiceSubscriptionEntitlements(ctx, customer, enrolled.Subscription.ID)
	if err != nil || len(entitlementResult) != 2 || entitlementResult[0].Quantity != 3 {
		t.Fatalf("active entitlements must derive from the approved immutable snapshot: %#v %v", entitlementResult, err)
	}

	if _, err = pool.Exec(ctx, `
		CREATE OR REPLACE FUNCTION reject_test_subscription_transition() RETURNS trigger
		LANGUAGE plpgsql AS $$
		BEGIN
			RAISE EXCEPTION 'test audit persistence unavailable';
		END $$;
	`); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `
		CREATE TRIGGER zz_test_reject_subscription_transition
		BEFORE INSERT ON service_subscription_transitions
		FOR EACH ROW EXECUTE FUNCTION reject_test_subscription_transition();
	`); err != nil {
		t.Fatal(err)
	}
	if _, err = store.PauseServiceSubscription(ctx, customer, enrolled.Subscription.ID, "pause-audit-failure", "audit_failure"); err == nil {
		t.Fatal("transition persistence failure must abort pause")
	}
	if _, err = pool.Exec(ctx, "DROP TRIGGER zz_test_reject_subscription_transition ON service_subscription_transitions"); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "DROP FUNCTION reject_test_subscription_transition()"); err != nil {
		t.Fatal(err)
	}
	var afterAuditFailureState string
	if err = pool.QueryRow(ctx, "SELECT state FROM service_subscriptions WHERE id=$1", enrolled.Subscription.ID).Scan(&afterAuditFailureState); err != nil || afterAuditFailureState != "active" {
		t.Fatalf("failed audit write must roll back subscription state, state=%q err=%v", afterAuditFailureState, err)
	}
	var failedPauseCommandCount int
	if err = pool.QueryRow(ctx, `
		SELECT count(*) FROM service_subscription_commands
		WHERE tenant_id=$1 AND actor_identity_id=$2 AND command_type='pause' AND idempotency_key_hash=$3
	`, tenantID, customerID, serviceKeyHash("pause-audit-failure")).Scan(&failedPauseCommandCount); err != nil || failedPauseCommandCount != 0 {
		t.Fatalf("failed audit write must roll back idempotency command, count=%d err=%v", failedPauseCommandCount, err)
	}

	periodStart := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	periodEnd := time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)
	if _, _, err = store.CreateServiceSubscriptionBillingIntent(ctx, otherTenantCustomer, enrolled.Subscription.ID, "billing-cross-tenant", periodStart, periodEnd); !errors.Is(err, ErrServiceSubscriptionNotFound) {
		t.Fatalf("cross-tenant billing intent must be hidden: %v", err)
	}
	intent, created, err := store.CreateServiceSubscriptionBillingIntent(ctx, customer, enrolled.Subscription.ID, "billing-1", periodStart, periodEnd)
	if err != nil || !created || intent.AmountMinor != 4500 || intent.Currency != "USD" {
		t.Fatalf("create billing intent: %#v created=%v err=%v", intent, created, err)
	}
	intentReplay, created, err := store.CreateServiceSubscriptionBillingIntent(ctx, customer, enrolled.Subscription.ID, "billing-1", periodStart, periodEnd)
	if err != nil || created || intentReplay.ID != intent.ID {
		t.Fatalf("billing intent replay: %#v created=%v err=%v", intentReplay, created, err)
	}
	if _, _, err = store.CreateServiceSubscriptionBillingIntent(ctx, customer, enrolled.Subscription.ID, "billing-2", periodStart, periodEnd); !errors.Is(err, ErrServiceSubscriptionBillingIntentConflict) {
		t.Fatalf("duplicate subscription period must conflict: %v", err)
	}
	outcome, err := store.recordServiceSubscriptionUnknownBillingOutcome(ctx, intent.ID, "offline_fake", "provider_timeout", nil)
	if err != nil || outcome.Outcome != "unknown" || outcome.SourceKind != "offline_fake" {
		t.Fatalf("record unknown billing outcome: %#v %v", outcome, err)
	}
	outcomeReplay, err := store.recordServiceSubscriptionUnknownBillingOutcome(ctx, intent.ID, "offline_fake", "provider_timeout", nil)
	if err != nil || outcomeReplay.ID != outcome.ID || outcomeReplay.SourceKind != "offline_fake" {
		t.Fatalf("unknown billing outcome replay: %#v %v", outcomeReplay, err)
	}

	invalidOutcomeID, err := newID()
	if err != nil { t.Fatal(err) }
	if _, err = pool.Exec(ctx, `
		INSERT INTO service_subscription_billing_outcomes(id,intent_id,sequence_no,outcome,reason_code,source_kind)
		VALUES($1,$2,2,'succeeded','provider_success','offline_fake')
	`, invalidOutcomeID, intent.ID); err == nil {
		t.Fatal("PRICE-004 must not persist successful payment outcomes while billing is disabled")
	}
	if _, err = store.recordServiceSubscriptionUnknownBillingOutcome(ctx, intent.ID, "offline_fake", "provider_declined", nil); !errors.Is(err, ErrServiceSubscriptionBillingOutcomeConflict) {
		t.Fatalf("changed billing outcome must conflict: %v", err)
	}
	if _, err = store.recordServiceSubscriptionUnknownBillingOutcome(ctx, intent.ID, "system_reconciliation", "provider_timeout", nil); !errors.Is(err, ErrServiceSubscriptionBillingOutcomeConflict) {
		t.Fatalf("changed billing outcome source must conflict: %v", err)
	}
	adapter := &servicePackageTestBillingAdapter{}
	if err = store.requestServiceSubscriptionBillingAttempt(ctx, intent.ID, adapter); !errors.Is(err, ErrServiceSubscriptionBillingDisabled) || adapter.called {
		t.Fatalf("real billing execution must remain disabled and must not call an adapter: err=%v called=%v", err, adapter.called)
	}

	racing, err := store.EnrollServicePackage(ctx, customer, published.ID, "enroll-race", time.Now().UTC().Add(time.Hour))
	if err != nil { t.Fatalf("create transition-race subscription: %v", err) }
	if _, err = store.ApproveServiceSubscription(ctx, customer, racing.Subscription.ID, racing.Subscription.SnapshotSHA256, "approve-race"); err != nil { t.Fatalf("approve transition-race subscription: %v", err) }
	var raceTransitionsBefore int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM service_subscription_transitions WHERE subscription_id=$1", racing.Subscription.ID).Scan(&raceTransitionsBefore); err != nil {
		t.Fatalf("count transition audit before race: %v", err)
	}
	var racePauseErr, raceCancelErr error
	var raceWG sync.WaitGroup
	raceWG.Add(2)
	go func() { defer raceWG.Done(); _, racePauseErr = store.PauseServiceSubscription(ctx, customer, racing.Subscription.ID, "race-pause", "race_pause") }()
	go func() { defer raceWG.Done(); _, raceCancelErr = store.CancelServiceSubscription(ctx, customer, racing.Subscription.ID, "race-cancel", "race_cancel") }()
	raceWG.Wait()
	if raceCancelErr != nil { t.Fatalf("cancel must win or follow pause in transition race: %v", raceCancelErr) }
	if racePauseErr != nil && !errors.Is(racePauseErr, ErrServiceSubscriptionStateConflict) { t.Fatalf("pause race returned unexpected error: %v", racePauseErr) }
	var raceState string
	if err = pool.QueryRow(ctx, "SELECT state FROM service_subscriptions WHERE id=$1", racing.Subscription.ID).Scan(&raceState); err != nil || raceState != "cancelled" {
		t.Fatalf("transition race must end cancelled, state=%q err=%v", raceState, err)
	}
	var raceTransitions int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM service_subscription_transitions WHERE subscription_id=$1", racing.Subscription.ID).Scan(&raceTransitions); err != nil {
		t.Fatalf("count transition audit after race: %v", err)
	}
	raceTransitionsAdded := raceTransitions - raceTransitionsBefore
	if raceTransitionsAdded < 1 || raceTransitionsAdded > 2 {
		t.Fatalf("transition race must append one or two audit rows, before=%d after=%d added=%d", raceTransitionsBefore, raceTransitions, raceTransitionsAdded)
	}

	resumeRace, err := store.EnrollServicePackage(ctx, customer, published.ID, "enroll-resume-race", time.Now().UTC().Add(time.Hour))
	if err != nil { t.Fatalf("create resume-race subscription: %v", err) }
	if _, err = store.ApproveServiceSubscription(ctx, customer, resumeRace.Subscription.ID, resumeRace.Subscription.SnapshotSHA256, "approve-resume-race"); err != nil { t.Fatalf("approve resume-race subscription: %v", err) }
	if _, err = store.PauseServiceSubscription(ctx, customer, resumeRace.Subscription.ID, "pause-before-race", "race_setup"); err != nil { t.Fatalf("pause resume-race subscription: %v", err) }
	var resumeErr, pauseAgainErr error
	var resumePauseWG sync.WaitGroup
	resumePauseWG.Add(2)
	go func() { defer resumePauseWG.Done(); _, resumeErr = store.ResumeServiceSubscription(ctx, customer, resumeRace.Subscription.ID, "resume-pause-race", "race_resume") }()
	go func() { defer resumePauseWG.Done(); _, pauseAgainErr = store.PauseServiceSubscription(ctx, customer, resumeRace.Subscription.ID, "pause-pause-race", "race_pause") }()
	resumePauseWG.Wait()
	if resumeErr != nil && !errors.Is(resumeErr, ErrServiceSubscriptionStateConflict) { t.Fatalf("resume/pause race resume result: %v", resumeErr) }
	if pauseAgainErr != nil && !errors.Is(pauseAgainErr, ErrServiceSubscriptionStateConflict) { t.Fatalf("resume/pause race pause result: %v", pauseAgainErr) }
	var resumePauseState string
	if err = pool.QueryRow(ctx, "SELECT state FROM service_subscriptions WHERE id=$1", resumeRace.Subscription.ID).Scan(&resumePauseState); err != nil || (resumePauseState != "active" && resumePauseState != "paused") {
		t.Fatalf("resume/pause race must preserve a valid nonterminal state, state=%q err=%v", resumePauseState, err)
	}
	if resumePauseState == "active" {
		if _, err = store.PauseServiceSubscription(ctx, customer, resumeRace.Subscription.ID, "pause-before-cancel-race", "race_setup"); err != nil { t.Fatalf("re-pause before cancel/resume race: %v", err) }
	}
	var cancelResumeErr, resumeCancelErr error
	var cancelResumeWG sync.WaitGroup
	cancelResumeWG.Add(2)
	go func() { defer cancelResumeWG.Done(); _, cancelResumeErr = store.CancelServiceSubscription(ctx, customer, resumeRace.Subscription.ID, "cancel-resume-race", "race_cancel") }()
	go func() { defer cancelResumeWG.Done(); _, resumeCancelErr = store.ResumeServiceSubscription(ctx, customer, resumeRace.Subscription.ID, "resume-cancel-race", "race_resume") }()
	cancelResumeWG.Wait()
	if cancelResumeErr != nil { t.Fatalf("cancel/resume race cancellation must commit: %v", cancelResumeErr) }
	if resumeCancelErr != nil && !errors.Is(resumeCancelErr, ErrServiceSubscriptionStateConflict) { t.Fatalf("cancel/resume race resume result: %v", resumeCancelErr) }
	var cancelResumeState string
	if err = pool.QueryRow(ctx, "SELECT state FROM service_subscriptions WHERE id=$1", resumeRace.Subscription.ID).Scan(&cancelResumeState); err != nil || cancelResumeState != "cancelled" {
		t.Fatalf("cancel/resume race must end cancelled, state=%q err=%v", cancelResumeState, err)
	}
	paused, err := store.PauseServiceSubscription(ctx, customer, enrolled.Subscription.ID, "approve-1", "customer_requested")
	if err != nil || paused.Subscription.State != "paused" {
		t.Fatalf("pause subscription: %#v %v", paused, err)
	}

	approvalReplayAfterPause, err := store.ApproveServiceSubscription(
		ctx, customer, enrolled.Subscription.ID, enrolled.Subscription.SnapshotSHA256, "approve-1",
	)
	if err != nil || !approvalReplayAfterPause.Replayed || approvalReplayAfterPause.Subscription.State != "active" {
		t.Fatalf("approval replay must return its original active result after pause: %#v %v", approvalReplayAfterPause, err)
	}
	enrollmentReplayAfterApproval, err := store.EnrollServicePackage(ctx, customer, published.ID, "enroll-1", expiresAt)
	if err != nil || !enrollmentReplayAfterApproval.Replayed || enrollmentReplayAfterApproval.Subscription.State != "pending_approval" {
		t.Fatalf("enrollment replay must return its original pending result after approval: %#v %v", enrollmentReplayAfterApproval, err)
	}
	if _, err = store.ListActiveServiceSubscriptionEntitlements(ctx, customer, enrolled.Subscription.ID); !errors.Is(err, ErrServiceSubscriptionStateConflict) {
		t.Fatalf("paused subscription must not grant entitlements: %v", err)
	}
	resumed, err := store.ResumeServiceSubscription(ctx, customer, enrolled.Subscription.ID, "resume-1", "customer_resumed")
	if err != nil || resumed.Subscription.State != "active" {
		t.Fatalf("resume subscription: %#v %v", resumed, err)
	}
	cancelled, err := store.CancelServiceSubscription(ctx, customer, enrolled.Subscription.ID, "cancel-1", "customer_cancelled")
	if err != nil || cancelled.Subscription.State != "cancelled" {
		t.Fatalf("cancel subscription: %#v %v", cancelled, err)
	}
	if _, err = store.ResumeServiceSubscription(ctx, customer, enrolled.Subscription.ID, "resume-after-cancel", "retry"); !errors.Is(err, ErrServiceSubscriptionStateConflict) {
		t.Fatalf("cancelled subscription is terminal: %v", err)
	}
	if _, err = pool.Exec(ctx, "UPDATE service_subscriptions SET state='active' WHERE id=$1", enrolled.Subscription.ID); err == nil {
		t.Fatal("database must reject state changes without a new transition record")
	}

	expiring, err := store.EnrollServicePackage(ctx, customer, published.ID, "enroll-expiring", time.Now().UTC().Add(1200*time.Millisecond))
	if err != nil {
		t.Fatalf("create expiring subscription: %v", err)
	}
	time.Sleep(1300 * time.Millisecond)
	if _, err = store.ApproveServiceSubscription(ctx, customer, expiring.Subscription.ID, expiring.Subscription.SnapshotSHA256, "approve-expired"); !errors.Is(err, ErrServiceSubscriptionApprovalExpired) {
		t.Fatalf("expired approval must fail closed: %v", err)
	}
	expired, err := store.ExpirePendingServiceSubscription(ctx, expiring.Subscription.ID)
	if err != nil || expired.Subscription.State != "expired" {
		t.Fatalf("expire pending subscription: %#v %v", expired, err)
	}
	expiredReplay, err := store.ExpirePendingServiceSubscription(ctx, expiring.Subscription.ID)
	if err != nil || !expiredReplay.Replayed || expiredReplay.Subscription.State != "expired" {
		t.Fatalf("expiration replay: %#v %v", expiredReplay, err)
	}

	rejectedPending, err := store.EnrollServicePackage(ctx, customer, published.ID, "enroll-rejected", time.Now().UTC().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	rejected, err := store.RejectServiceSubscription(ctx, customer, rejectedPending.Subscription.ID,
		rejectedPending.Subscription.SnapshotSHA256, "reject-1", "customer_declined")
	if err != nil || rejected.Subscription.State != "rejected" {
		t.Fatalf("reject subscription: %#v %v", rejected, err)
	}

	for _, statement := range []struct {
		name string
		sql string
		args []any
	}{
		{"snapshot", "UPDATE service_subscription_snapshots SET amount_minor=1 WHERE subscription_id=$1", []any{enrolled.Subscription.ID}},
		{"command", "UPDATE service_subscription_commands SET result_state='paused' WHERE subscription_id=$1", []any{enrolled.Subscription.ID}},
		{"transition", "UPDATE service_subscription_transitions SET reason='rewritten' WHERE subscription_id=$1", []any{enrolled.Subscription.ID}},
		{"approval", "UPDATE service_subscription_approvals SET reason='rewritten' WHERE subscription_id=$1", []any{enrolled.Subscription.ID}},
		{"billing intent", "UPDATE service_subscription_billing_intents SET amount_minor=1 WHERE id=$1", []any{intent.ID}},
		{"billing outcome", "UPDATE service_subscription_billing_outcomes SET reason_code='rewritten' WHERE intent_id=$1", []any{intent.ID}},
	} {
		if _, err = pool.Exec(ctx, statement.sql, statement.args...); err == nil {
			t.Fatalf("%s records must be append-only", statement.name)
		}
	}
	if _, err = pool.Exec(ctx, "TRUNCATE service_subscription_snapshots"); err == nil {
		t.Fatal("subscription snapshots must reject TRUNCATE")
	}

	for _, statement := range []struct {
		name string
		sql string
		args []any
	}{
		{"snapshot delete", "DELETE FROM service_subscription_snapshots WHERE subscription_id=$1", []any{enrolled.Subscription.ID}},
		{"command delete", "DELETE FROM service_subscription_commands WHERE subscription_id=$1", []any{enrolled.Subscription.ID}},
		{"transition delete", "DELETE FROM service_subscription_transitions WHERE subscription_id=$1", []any{enrolled.Subscription.ID}},
		{"approval delete", "DELETE FROM service_subscription_approvals WHERE subscription_id=$1", []any{enrolled.Subscription.ID}},
		{"billing intent delete", "DELETE FROM service_subscription_billing_intents WHERE id=$1", []any{intent.ID}},
		{"billing outcome delete", "DELETE FROM service_subscription_billing_outcomes WHERE intent_id=$1", []any{intent.ID}},
	} {
		if _, err = pool.Exec(ctx, statement.sql, statement.args...); err == nil {
			t.Fatalf("%s must be rejected", statement.name)
		}
	}
	for _, table := range []string{
		"service_subscription_commands",
		"service_subscription_transitions",
		"service_subscription_approvals",
		"service_subscription_billing_intents",
		"service_subscription_billing_outcomes",
	} {
		if _, err = pool.Exec(ctx, "TRUNCATE "+table); err == nil {
			t.Fatalf("%s must reject TRUNCATE", table)
		}
	}
	priceVersion2ID, err := newID()
	if err != nil { t.Fatal(err) }
	if _, err = pool.Exec(ctx, "INSERT INTO service_price_versions(id,menu_id,version_no,amount_minor,currency) VALUES($1,$2,2,5000,$3)", priceVersion2ID, menuID, "USD"); err != nil { t.Fatal(err) }
	if _, err = pool.Exec(ctx, "UPDATE service_price_menus SET active_version_id=$2 WHERE id=$1", menuID, priceVersion2ID); err != nil { t.Fatal(err) }
	if _, err = store.EnrollServicePackage(ctx, customer, published.ID, "stale-price-enroll", time.Now().UTC().Add(time.Hour)); !errors.Is(err, ErrPriceUnavailable) {
		t.Fatalf("inactive price-version package must not accept new enrollment: %v", err)
	}
	staleDraft, err := store.CreateServicePackageVersionDraft(ctx, operator, pkg.ID, priceVersionID, "stale-price-draft", "month", 1, entitlements)
	if err != nil { t.Fatalf("create stale price draft: %v", err) }
	if _, err = store.PublishServicePackageVersion(ctx, operator, staleDraft.ID, "stale-price-publish"); !errors.Is(err, ErrPriceUnavailable) {
		t.Fatalf("inactive price version must not be published: %v", err)
	}
	newPriceDraft, err := store.CreateServicePackageVersionDraft(ctx, operator, pkg.ID, priceVersion2ID, "new-price-draft", "month", 1, entitlements)
	if err != nil { t.Fatalf("create package version for new price: %v", err) }
	newPricePublished, err := store.PublishServicePackageVersion(ctx, operator, newPriceDraft.ID, "new-price-publish")
	if err != nil || newPricePublished.Status != "published" { t.Fatalf("publish package version for new price: %#v %v", newPricePublished, err) }
	newPriceEnrollment, err := store.EnrollServicePackage(ctx, customer, newPricePublished.ID, "new-price-enroll", time.Now().UTC().Add(time.Hour))
	if err != nil { t.Fatalf("enroll new package price version: %v", err) }
	if newPriceEnrollment.Subscription.AmountMinor != 5000 || newPriceEnrollment.Subscription.Currency != "USD" || newPriceEnrollment.Subscription.PriceVersionID != priceVersion2ID {
		t.Fatalf("new enrollment must pin new price snapshot: %#v", newPriceEnrollment.Subscription)
	}
	if _, err = store.ListActiveServiceSubscriptionEntitlements(ctx, customer, newPriceEnrollment.Subscription.ID); !errors.Is(err, ErrServiceSubscriptionStateConflict) {
		t.Fatalf("pending subscription must not grant entitlements: %v", err)
	}
	var oldSnapshotAmount int64
	var oldSnapshotCurrency, oldSnapshotPriceVersion string
	if err = pool.QueryRow(ctx, "SELECT amount_minor,currency,price_version_id FROM service_subscription_snapshots WHERE subscription_id=$1", enrolled.Subscription.ID).Scan(&oldSnapshotAmount, &oldSnapshotCurrency, &oldSnapshotPriceVersion); err != nil { t.Fatal(err) }
	if oldSnapshotAmount != 4500 || oldSnapshotCurrency != "USD" || oldSnapshotPriceVersion != priceVersionID {
		t.Fatalf("later price publication must not reprice existing subscription: amount=%d currency=%s price_version=%s", oldSnapshotAmount, oldSnapshotCurrency, oldSnapshotPriceVersion)
	}
}

type servicePackageTestBillingAdapter struct { called bool }

func (a *servicePackageTestBillingAdapter) Attempt(context.Context, ServiceSubscriptionBillingIntent) (string, error) {
	a.called = true
	return "succeeded", nil
}

func int64Ptr(value int64) *int64 {
	return &value
}
