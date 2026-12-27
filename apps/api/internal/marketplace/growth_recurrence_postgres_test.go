package marketplace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/growth"
)

func applyGrowthRecurrenceTestMigrations(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join("..", "..", "migrations"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".sql" {
			continue
		}
		if entry.Name() == "089_dispatch_ranking_configs.sql" {
            var rankingSchemaInstalled bool
            if err = pool.QueryRow(ctx, "SELECT to_regclass('dispatch_ranking_configs') IS NOT NULL").Scan(&rankingSchemaInstalled); err != nil {
                t.Fatal(err)
            }
            if rankingSchemaInstalled {
                continue
            }
        }
        if entry.Name() == "086_operator_feature_flags.sql" {
			var featureFlagSchemaInstalled bool
			if err = pool.QueryRow(ctx, "SELECT to_regclass('operator_feature_flag_settings') IS NOT NULL").Scan(&featureFlagSchemaInstalled); err != nil { t.Fatal(err) }
			if featureFlagSchemaInstalled { continue }
		}
		if entry.Name() == "085_dispatch_strategies_reassignment.sql" {
			var strategySchemaInstalled bool
			if err = pool.QueryRow(ctx, `SELECT to_regclass('dispatch_strategy_configs') IS NOT NULL`).Scan(&strategySchemaInstalled); err != nil {
				t.Fatal(err)
			}
			if strategySchemaInstalled {
				continue
			}
		}
		raw, readErr := os.ReadFile(filepath.Join("..", "..", "migrations", entry.Name()))
		if readErr != nil {
			t.Fatalf("read %s: %v", entry.Name(), readErr)
		}
		if entry.Name() == "080_dispatch_capacity_controls.sql" {
			var capacitySchemaInstalled bool
			if err = pool.QueryRow(ctx, `SELECT to_regclass('dispatch_capacity_scopes') IS NOT NULL AND to_regclass('dispatch_capacity_scope_audit') IS NOT NULL`).Scan(&capacitySchemaInstalled); err != nil {
				t.Fatal(err)
			}
			if capacitySchemaInstalled {
				continue
			}
		}
		if _, err = execMigrationScript(ctx, pool, raw); err != nil {
			t.Fatalf("apply %s: %v", entry.Name(), err)
		}
	}
}

func TestGrowthRecurrencePersistenceAndOccurrenceLeasePostgres(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	applyGrowthRecurrenceTestMigrations(t, ctx, pool)

	seedID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	tenantID := "growth-tenant-" + seedID[:8]
	customerID := "growth-customer-" + seedID
	otherCustomerID := "growth-other-customer-" + seedID
	operatorID := "growth-operator-" + seedID
	insertServicePackageTestIdentity(t, ctx, pool, customerID, tenantID, RoleCustomer)
	insertServicePackageTestIdentity(t, ctx, pool, otherCustomerID, tenantID, RoleCustomer)
	if _, err = pool.Exec(ctx, "INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)",
		operatorID, fmt.Sprintf("+1%014d", time.Now().UnixNano()%100000000000000)); err != nil {
		t.Fatal(err)
	}
	operator := Actor{SubjectID: operatorID, TenantID: platformTenantID, Role: RoleOperator}
	if err = ensureTestOperatorGrants(ctx, pool, operator, ActionCatalogManage); err != nil {
		t.Fatal(err)
	}
	customer := Actor{SubjectID: customerID, TenantID: tenantID, Role: RoleCustomer}

	marketCode := unusedServicePackageTestMarket(t, ctx, pool)
	if _, err = pool.Exec(ctx, `INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled)
		VALUES($1,'en','USD','UTC','growth-test-v1',true)`, marketCode); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO market_locales(market_code,locale,is_default)
		VALUES($1,'en',true)`, marketCode); err != nil {
		t.Fatal(err)
	}
	categoryID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO service_categories(id,slug,display_name,enabled)
		VALUES($1,$2,'Growth recurrence test category',true)`, categoryID, "growth-test-"+seedID[:8]); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO market_category_visibility(market_code,category_id,visible)
		VALUES($1,$2,true)`, marketCode, categoryID); err != nil {
		t.Fatal(err)
	}
	menuID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO service_price_menus(id,category_id,service_code)
		VALUES($1,$2,'growth-recurrence-test')`, menuID, categoryID); err != nil {
		t.Fatal(err)
	}
	priceVersionID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO service_price_versions(id,menu_id,version_no,amount_minor,currency)
		VALUES($1,$2,1,4500,'USD')`, priceVersionID, menuID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "UPDATE service_price_menus SET active_version_id=$2 WHERE id=$1", menuID, priceVersionID); err != nil {
		t.Fatal(err)
	}

	store := &Store{DB: pool}
	pkg, err := store.CreateServicePackage(ctx, operator, marketCode, menuID, "growth-package-create")
	if err != nil {
		t.Fatalf("create service package: %v", err)
	}
	draft, err := store.CreateServicePackageVersionDraft(ctx, operator, pkg.ID, priceVersionID, "growth-version-create", "month", 1,
		[]ServicePackageEntitlement{{Code: "cleaning-visits", Quantity: 1, Unit: "visit"}})
	if err != nil {
		t.Fatalf("create package version draft: %v", err)
	}
	published, err := store.PublishServicePackageVersion(ctx, operator, draft.ID, "growth-version-publish")
	if err != nil {
		t.Fatalf("publish package version: %v", err)
	}
	enrolled, err := store.EnrollServicePackage(ctx, customer, published.ID, "growth-subscription-enroll", time.Now().UTC().Add(time.Hour))
	if err != nil {
		t.Fatalf("enroll package: %v", err)
	}
	if enrolled.Subscription.State != "pending_approval" {
		t.Fatalf("subscription state = %q, want pending_approval", enrolled.Subscription.State)
	}
	if _, err = store.ApproveServiceSubscription(ctx, customer, enrolled.Subscription.ID, enrolled.Subscription.SnapshotSHA256, "growth-subscription-approve"); err != nil {
		t.Fatalf("approve service subscription: %v", err)
	}
	newActivePriceVersionID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO service_price_versions(id,menu_id,version_no,amount_minor,currency)
		VALUES($1,$2,2,5900,'USD')`, newActivePriceVersionID, menuID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "UPDATE service_price_menus SET active_version_id=$2 WHERE id=$1", menuID, newActivePriceVersionID); err != nil {
		t.Fatal(err)
	}

	repository, err := growth.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	addressID := "growth-address-" + seedID
	if _, err = pool.Exec(ctx, `INSERT INTO customer_addresses(
		id,identity_id,tenant_id,market_code,locale,label,address_line1,locality,country_code,formatted_address,is_default
	) VALUES($1,$2,$3,$4,'en','Home','1 Example Street','Test City',$5,'1 Example Street, Test City',true)`,
		addressID, customerID, tenantID, marketCode, marketCode); err != nil {
		t.Fatal(err)
	}
	catalogDir := t.TempDir()
	catalogVersion := "growth-test-v1"
	catalogDocument := `{
		"market_code":"` + marketCode + `",
		"catalog_version":"growth-test-v1",
		"default_locale":"en",
		"supported_locales":["en"],
		"nodes":[
			{"code":"R1","parent_code":null,"level":"region","active":true,"sort_order":1,"labels":{"en":"Test Region"}},
			{"code":"C1","parent_code":"R1","level":"city","active":true,"sort_order":1,"labels":{"en":"Test City"}},
			{"code":"A1","parent_code":"C1","level":"area","active":true,"sort_order":1,"labels":{"en":"Test Area"}}
		]
	}`
	if err = os.WriteFile(filepath.Join(catalogDir, marketCode+".json"), []byte(catalogDocument), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GEOGRAPHY_CATALOG_DIR", catalogDir)
	contextOrder, contextCreated, err := store.CreateScheduledOrderWithAddressAndAnswers(
		ctx, customer, "growth-context-order-"+seedID, menuID, time.Now().UTC().Add(2*time.Hour),
		marketCode, "R1", "C1", "A1", addressID, nil,
	)
	if err != nil || !contextCreated || contextOrder.ID == "" {
		t.Fatalf("create customer-selected fulfillment context order: %#v created=%v err=%v", contextOrder, contextCreated, err)
	}

	policy := growth.RecurrencePolicy{
		Reference: "package-version-" + published.ID,
		Version: 1,
		IntervalUnit: growth.IntervalDay,
		IntervalCount: 1,
		TimeZone: "UTC",
		Consent: growth.ConsentScope{MarketID: marketCode, Locale: "en", Purpose: growth.ConsentPurposeRecurringServiceFulfillment},
		FulfillmentContextOrderID: contextOrder.ID,
		GeographyCatalogVersion: catalogVersion,
	}
	approvedAt := time.Now().UTC().Truncate(time.Microsecond)
	anchorAt := approvedAt.Add(-time.Hour)
	cursor, policyID, err := repository.CreatePolicy(ctx, tenantID, enrolled.Subscription.ID, customerID, policy, anchorAt, approvedAt)
	if err != nil {
		t.Fatalf("create recurrence policy: %v", err)
	}
	if policyID == "" || cursor.NextOrdinal != 1 || cursor.PolicyID != policyID {
		t.Fatalf("unexpected initial recurrence cursor: %#v policy=%q", cursor, policyID)
	}
	if _, err = pool.Exec(ctx, `UPDATE growth_schedule_cursors
		SET next_ordinal = 2, next_scheduled_at = next_scheduled_at + interval '1 day'
		WHERE tenant_id = $1 AND subscription_id = $2`, tenantID, enrolled.Subscription.ID); err == nil {
		t.Fatal("database must reject cursor advancement without a created occurrence")
	}
	if _, err = pool.Exec(ctx, `UPDATE growth_recurrence_policies SET interval_count = 2
		WHERE id = $1 AND tenant_id = $2`, policyID, tenantID); err == nil {
		t.Fatal("database must reject mutation of a customer-approved recurrence policy")
	}

	processingNow := approvedAt.Add(24 * time.Hour)
	due, err := repository.ListDue(ctx, processingNow, 10)
	if err != nil {
		t.Fatalf("list due recurrence schedules: %v", err)
	}
	if len(due) != 1 || due[0].SubscriptionID != enrolled.Subscription.ID {
		t.Fatalf("due schedules = %#v, want the active subscription", due)
	}
	occurrence, claimed, err := repository.ClaimDue(ctx, due[0], "worker-one", processingNow, processingNow.Add(5*time.Minute))
	if err != nil || !claimed || occurrence.Status != growth.OccurrenceProcessing || occurrence.AttemptCount != 1 {
		t.Fatalf("first occurrence claim: %#v claimed=%v err=%v", occurrence, claimed, err)
	}
	secondClaim, claimed, err := repository.ClaimDue(ctx, due[0], "worker-two", processingNow, processingNow.Add(5*time.Minute))
	if err != nil || claimed {
		t.Fatalf("unexpired occurrence lease must exclude a second worker: %#v claimed=%v err=%v", secondClaim, claimed, err)
	}

	retryAt := processingNow.Add(time.Minute)
	if err = repository.MarkFailure(ctx, tenantID, occurrence.ID, "worker-one", growth.OccurrenceRetryableFailed, "transient_test", &retryAt); err != nil {
		t.Fatalf("record retryable failure: %v", err)
	}
	notDue, err := repository.ListDue(ctx, processingNow, 10)
	if err != nil || len(notDue) != 0 {
		t.Fatalf("retry must not run before its explicit next_attempt_at: %#v %v", notDue, err)
	}
	retryDue, err := repository.ListDue(ctx, processingNow.Add(2*time.Minute), 10)
	if err != nil || len(retryDue) != 1 {
		t.Fatalf("retry should become due at its explicit retry time: %#v %v", retryDue, err)
	}
	occurrence, claimed, err = repository.ClaimDue(ctx, retryDue[0], "worker-two", processingNow.Add(2*time.Minute), processingNow.Add(7*time.Minute))
	if err != nil || !claimed || occurrence.Status != growth.OccurrenceProcessing || occurrence.AttemptCount != 2 {
		t.Fatalf("retry occurrence claim: %#v claimed=%v err=%v", occurrence, claimed, err)
	}
	if err = repository.MarkFailure(ctx, tenantID, occurrence.ID, "worker-two", growth.OccurrenceConsentBlocked, "consent_required", nil); err != nil {
		t.Fatalf("record consent block: %v", err)
	}
	blockedDue, err := repository.ListDue(ctx, processingNow.Add(3*time.Minute), 10)
	if err != nil || len(blockedDue) != 1 {
		t.Fatalf("consent-blocked occurrence must remain visible and unadvanced: %#v %v", blockedDue, err)
	}
	blocked, claimed, err := repository.ClaimDue(ctx, blockedDue[0], "worker-three", processingNow.Add(3*time.Minute), processingNow.Add(8*time.Minute))
	if err != nil || !claimed || blocked.Status != growth.OccurrenceConsentBlocked || blocked.AttemptCount != 2 {
		t.Fatalf("consent-blocked occurrence must not consume an attempt or lease: %#v claimed=%v err=%v", blocked, claimed, err)
	}
	if err = repository.RequeueConsentBlocked(ctx, tenantID, occurrence.ID); err != nil {
		t.Fatalf("requeue after consent.Require succeeds: %v", err)
	}
	dueAgain, err := repository.ListDue(ctx, processingNow.Add(3*time.Minute), 10)
	if err != nil || len(dueAgain) != 1 {
		t.Fatalf("re-authorized occurrence should be due with the same identity: %#v %v", dueAgain, err)
	}
	occurrence, claimed, err = repository.ClaimDue(ctx, dueAgain[0], "worker-three", processingNow.Add(3*time.Minute), processingNow.Add(8*time.Minute))
	if err != nil || !claimed || occurrence.Status != growth.OccurrenceProcessing || occurrence.AttemptCount != 3 {
		t.Fatalf("re-authorized occurrence claim: %#v claimed=%v err=%v", occurrence, claimed, err)
	}

	wrongKeyOrder, wrongKeyCreated, err := store.CreateScheduledOrderForSubscriptionOccurrence(
		ctx, customer, enrolled.Subscription.ID, "wrong-"+occurrence.IdempotencyKey,
		occurrence.ScheduledAt, "R1", "C1", "A1", addressID, nil,
	)
	if err != nil || !wrongKeyCreated {
		t.Fatalf("create wrong-key control order: %#v created=%v err=%v", wrongKeyOrder, wrongKeyCreated, err)
	}
	if err = repository.CompleteOccurrence(ctx, tenantID, occurrence.ID, "worker-three", wrongKeyOrder.ID, processingNow.Add(4*time.Minute)); err == nil {
		t.Fatal("occurrence must reject an order whose idempotency key differs from the occurrence key")
	}

	resolvedContext, err := store.ResolveRecurringFulfillmentContext(ctx, customer, enrolled.Subscription.ID, contextOrder.ID, catalogVersion)
	if err != nil {
		t.Fatalf("resolve pinned fulfillment context: %v", err)
	}
	order, created, err := store.CreateScheduledOrderForSubscriptionOccurrenceWithContext(
		ctx, customer, enrolled.Subscription.ID, occurrence.ID, "worker-three", occurrence.IdempotencyKey, occurrence.ScheduledAt, resolvedContext,
	)
	if err != nil || !created {
		t.Fatalf("create pinned-price occurrence order: %#v created=%v err=%v", order, created, err)
	}
	if order.PriceVersionID == nil || *order.PriceVersionID != priceVersionID {
		t.Fatalf("occurrence order price version = %v, want immutable subscription snapshot %q (not current menu version %q)", order.PriceVersionID, priceVersionID, newActivePriceVersionID)
	}
	if err = repository.CompleteOccurrence(ctx, tenantID, occurrence.ID, "worker-three", order.ID, processingNow.Add(4*time.Minute)); err != nil {
		t.Fatalf("complete occurrence and advance cursor: %v", err)
	}
	afterCompletion, err := repository.ListDue(ctx, processingNow.Add(4*time.Minute), 10)
	if err != nil || len(afterCompletion) != 0 {
		t.Fatalf("cursor must advance only after the order is created: %#v %v", afterCompletion, err)
	}
	var storedStatus, storedOrderID string
	var storedOrdinal int64
	if err = pool.QueryRow(ctx, `SELECT o.status, o.order_id, c.next_ordinal
		FROM growth_occurrences o
		JOIN growth_schedule_cursors c
		  ON c.tenant_id=o.tenant_id AND c.subscription_id=o.subscription_id
		WHERE o.id=$1`, occurrence.ID).Scan(&storedStatus, &storedOrderID, &storedOrdinal); err != nil {
		t.Fatal(err)
	}
	if storedStatus != "created" || storedOrderID != order.ID || storedOrdinal != 2 {
		t.Fatalf("persisted occurrence/cursor mismatch: status=%q order=%q ordinal=%d", storedStatus, storedOrderID, storedOrdinal)
	}
	lockTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lockTx.Rollback(ctx)
	if _, err = lockTx.Exec(ctx, "SELECT id FROM service_subscriptions WHERE id=$1 FOR UPDATE", enrolled.Subscription.ID); err != nil {
		_ = lockTx.Rollback(ctx)
		t.Fatalf("hold subscription row lock: %v", err)
	}
	type orderResult struct {
		order   Order
		created bool
		err     error
	}
	orderResultCh := make(chan orderResult, 1)
	started := make(chan struct{})
	go func() {
		close(started)
		lockedOrder, lockedCreated, lockedErr := store.CreateScheduledOrderForSubscriptionOccurrence(
			ctx, customer, enrolled.Subscription.ID, "growth-lock-boundary-"+seedID,
			processingNow.Add(48*time.Hour), "R1", "C1", "A1", addressID, nil,
		)
		orderResultCh <- orderResult{order: lockedOrder, created: lockedCreated, err: lockedErr}
	}()
	<-started
	select {
	case result := <-orderResultCh:
		_ = lockTx.Rollback(ctx)
		t.Fatalf("occurrence order creation bypassed the Pricing subscription row lock: %#v", result)
	case <-time.After(100 * time.Millisecond):
	}
	if err = lockTx.Commit(ctx); err != nil {
		t.Fatalf("release subscription row lock: %v", err)
	}
	select {
	case result := <-orderResultCh:
		if result.err != nil || !result.created || result.order.ID == "" {
			t.Fatalf("order creation after subscription lock release: %#v", result)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("order creation did not resume after subscription row lock release")
	}
	if _, err = store.PauseServiceSubscription(ctx, customer, enrolled.Subscription.ID, "growth-subscription-pause", "pause after occurrence"); err != nil {
		t.Fatalf("pause subscription after occurrence: %v", err)
	}
	replayedOrder, replayFound, err := store.FindExistingScheduledOrderForOccurrence(
		ctx, customer, enrolled.Subscription.ID, occurrence.ID, occurrence.IdempotencyKey, occurrence.ScheduledAt,
		contextOrder.ID, catalogVersion,
	)
	if err != nil || !replayFound || replayedOrder.ID != order.ID {
		t.Fatalf("paused subscription must still replay its existing order: %#v found=%v err=%v", replayedOrder, replayFound, err)
	}
	if _, _, err = store.CreateScheduledOrderForSubscriptionOccurrence(
		ctx, customer, enrolled.Subscription.ID, "growth-new-after-pause-"+seedID,
		occurrence.ScheduledAt.Add(24*time.Hour), "R1", "C1", "A1", addressID, nil,
	); err != ErrServiceSubscriptionStateConflict {
		t.Fatalf("paused subscription must reject a new occurrence, got %v", err)
	}
	if _, _, err = repository.CreatePolicy(ctx, tenantID, enrolled.Subscription.ID, otherCustomerID, policy, anchorAt, approvedAt); err == nil {
		t.Fatal("a different customer must not approve recurrence policy for this subscription")
	}

	// A pause suspends a claimed occurrence without consuming an attempt.
	// Releasing after a rapid resume is also safe because the transition audit
	// proves that the order-creation attempt lost the pause race.
	retryDraft, err := store.CreateServicePackageVersionDraft(ctx, operator, pkg.ID, newActivePriceVersionID,
		"growth-package-version-v2", "month", 1,
		[]ServicePackageEntitlement{{Code: "cleaning-visits", Quantity: 1, Unit: "visit"}})
	if err != nil {
		t.Fatalf("create second package version for new subscriptions: %v", err)
	}
	retryPublished, err := store.PublishServicePackageVersion(ctx, operator, retryDraft.ID, "growth-package-version-publish-v2")
	if err != nil {
		t.Fatalf("publish second package version for new subscriptions: %v", err)
	}
	if retryPublished.PriceVersionID != newActivePriceVersionID {
		t.Fatalf("second package version price = %q, want current menu version %q", retryPublished.PriceVersionID, newActivePriceVersionID)
	}
	pauseRetryEnrolled, err := store.EnrollServicePackage(ctx, customer, retryPublished.ID, "growth-pause-retry-enroll", time.Now().UTC().Add(time.Hour))
	if err != nil {
		t.Fatalf("enroll pause-retry subscription: %v", err)
	}
	if _, err = store.ApproveServiceSubscription(ctx, customer, pauseRetryEnrolled.Subscription.ID, pauseRetryEnrolled.Subscription.SnapshotSHA256, "growth-pause-retry-approve"); err != nil {
		t.Fatalf("approve pause-retry subscription: %v", err)
	}
	retryApprovedAt := time.Now().UTC().Truncate(time.Microsecond)
	retryAnchorAt := retryApprovedAt.Add(-24*time.Hour + 300*time.Millisecond)
	retryPolicy := policy
	retryPolicy.Reference = "package-version-" + published.ID + "-pause-retry"
	if _, _, err = repository.CreatePolicy(ctx, tenantID, pauseRetryEnrolled.Subscription.ID, customerID, retryPolicy, retryAnchorAt, retryApprovedAt); err != nil {
		t.Fatalf("create pause-retry recurrence policy: %v", err)
	}
	time.Sleep(400 * time.Millisecond)
	claimNow := time.Now().UTC()
	retrySchedules, err := repository.ListDue(ctx, claimNow, 10)
	if err != nil || len(retrySchedules) != 1 {
		t.Fatalf("due pause-retry schedule: %#v %v", retrySchedules, err)
	}
	claimedOccurrence, claimed, err := repository.ClaimDue(ctx, retrySchedules[0], "pause-worker", claimNow, claimNow.Add(5*time.Minute))
	if err != nil || !claimed || claimedOccurrence.AttemptCount != 1 {
		t.Fatalf("claim before pause: occurrence=%#v claimed=%v err=%v", claimedOccurrence, claimed, err)
	}
	if _, err = store.PauseServiceSubscription(ctx, customer, pauseRetryEnrolled.Subscription.ID, "growth-pause-retry-pause-1", "pause during claimed occurrence"); err != nil {
		t.Fatalf("pause during claimed occurrence: %v", err)
	}
	if err = repository.ReleasePausedLease(ctx, tenantID, claimedOccurrence.ID, "pause-worker"); err != nil {
		t.Fatalf("release occurrence lease after pause: %v", err)
	}
	var pausedStatus, pausedError string
	var pausedAttempts int
	if err = pool.QueryRow(ctx, `SELECT status,last_error_code,attempt_count FROM growth_occurrences WHERE id=$1`,
		claimedOccurrence.ID).Scan(&pausedStatus, &pausedError, &pausedAttempts); err != nil {
		t.Fatal(err)
	}
	if pausedStatus != "pending" || pausedError != "subscription_paused" || pausedAttempts != 1 {
		t.Fatalf("paused occurrence state = %q/%q/%d, want pending/subscription_paused/1", pausedStatus, pausedError, pausedAttempts)
	}
	if _, err = store.ResumeServiceSubscription(ctx, customer, pauseRetryEnrolled.Subscription.ID, "growth-pause-retry-resume-1", "resume same occurrence"); err != nil {
		t.Fatalf("resume same occurrence: %v", err)
	}
	resumeNow := time.Now().UTC()
	retrySchedules, err = repository.ListDue(ctx, resumeNow, 10)
	if err != nil || len(retrySchedules) != 1 {
		t.Fatalf("same occurrence should resume after pause: %#v %v", retrySchedules, err)
	}
	resumedOccurrence, claimed, err := repository.ClaimDue(ctx, retrySchedules[0], "resume-worker", resumeNow, resumeNow.Add(5*time.Minute))
	if err != nil || !claimed || resumedOccurrence.ID != claimedOccurrence.ID || resumedOccurrence.AttemptCount != 1 {
		t.Fatalf("resume must preserve occurrence identity and attempt budget: occurrence=%#v claimed=%v err=%v", resumedOccurrence, claimed, err)
	}
	if _, err = store.PauseServiceSubscription(ctx, customer, pauseRetryEnrolled.Subscription.ID, "growth-pause-retry-pause-2", "pause before lease release"); err != nil {
		t.Fatalf("pause for quick-resume race: %v", err)
	}
	if _, err = store.ResumeServiceSubscription(ctx, customer, pauseRetryEnrolled.Subscription.ID, "growth-pause-retry-resume-2", "resume before lease release"); err != nil {
		t.Fatalf("quick resume before lease release: %v", err)
	}
	if err = repository.ReleasePausedLease(ctx, tenantID, resumedOccurrence.ID, "resume-worker"); err != nil {
		t.Fatalf("release lease after quick resume: %v", err)
	}
	quickResumeNow := time.Now().UTC()
	retrySchedules, err = repository.ListDue(ctx, quickResumeNow, 10)
	if err != nil || len(retrySchedules) != 1 {
		t.Fatalf("quick-resumed occurrence should remain due: %#v %v", retrySchedules, err)
	}
	quickResumed, claimed, err := repository.ClaimDue(ctx, retrySchedules[0], "quick-resume-worker", quickResumeNow, quickResumeNow.Add(5*time.Minute))
	if err != nil || !claimed || quickResumed.ID != claimedOccurrence.ID || quickResumed.AttemptCount != 1 {
		t.Fatalf("quick resume must preserve the same attempt: occurrence=%#v claimed=%v err=%v", quickResumed, claimed, err)
	}
	if err = repository.MarkFailure(ctx, tenantID, quickResumed.ID, "quick-resume-worker", growth.OccurrenceTerminalFailed, "test_terminal", nil); err != nil {
		t.Fatalf("close pause-retry test occurrence: %v", err)
	}

	// An occurrence that became due while paused, but has no durable occurrence
	// record, is skipped to the first future instant after resume.
	skipEnrolled, err := store.EnrollServicePackage(ctx, customer, retryPublished.ID, "growth-skip-subscription-enroll", time.Now().UTC().Add(time.Hour))
	if err != nil {
		t.Fatalf("enroll skip-test subscription: %v", err)
	}
	if _, err = store.ApproveServiceSubscription(ctx, customer, skipEnrolled.Subscription.ID, skipEnrolled.Subscription.SnapshotSHA256, "growth-skip-subscription-approve"); err != nil {
		t.Fatalf("approve skip-test subscription: %v", err)
	}
	skipApprovedAt := time.Now().UTC().Truncate(time.Microsecond)
	skipAnchorAt := skipApprovedAt.Add(-24*time.Hour + time.Second)
	skipPolicy := policy
	skipPolicy.Reference = "package-version-" + retryPublished.ID + "-pause-skip"
	if _, _, err = repository.CreatePolicy(ctx, tenantID, skipEnrolled.Subscription.ID, customerID, skipPolicy, skipAnchorAt, skipApprovedAt); err != nil {
		t.Fatalf("create pause-skip recurrence policy: %v", err)
	}
	if _, err = store.PauseServiceSubscription(ctx, customer, skipEnrolled.Subscription.ID, "growth-skip-subscription-pause", "pause across first occurrence"); err != nil {
		t.Fatalf("pause skip-test subscription: %v", err)
	}
	time.Sleep(1100 * time.Millisecond)
	if _, err = store.ResumeServiceSubscription(ctx, customer, skipEnrolled.Subscription.ID, "growth-skip-subscription-resume", "resume after missed occurrence"); err != nil {
		t.Fatalf("resume skip-test subscription: %v", err)
	}
	resumedAt := time.Now().UTC()
	dueAfterSkip, err := repository.ListDue(ctx, resumedAt.Add(time.Second), 10)
	if err != nil {
		t.Fatalf("list due schedules after pause skip: %v", err)
	}
	for _, dueItem := range dueAfterSkip {
		if dueItem.SubscriptionID == skipEnrolled.Subscription.ID {
			t.Fatalf("missed paused occurrence must not be generated: %#v", dueItem)
		}
	}
	var skippedFrom, skippedTo int64
	var skippedAt time.Time
	if err = pool.QueryRow(ctx, `SELECT from_ordinal,to_ordinal,to_scheduled_at
		FROM growth_occurrence_skips WHERE tenant_id=$1 AND subscription_id=$2`,
		tenantID, skipEnrolled.Subscription.ID).Scan(&skippedFrom, &skippedTo, &skippedAt); err != nil {
		t.Fatalf("read occurrence skip audit: %v", err)
	}
	if skippedFrom != 1 || skippedTo != 2 || !skippedAt.After(resumedAt) {
		t.Fatalf("pause skip audit = %d->%d at %s, want 1->2 after %s", skippedFrom, skippedTo, skippedAt, resumedAt)
	}
	var skippedOccurrenceCount int
	if err = pool.QueryRow(ctx, `SELECT COUNT(*) FROM growth_occurrences WHERE tenant_id=$1 AND subscription_id=$2`,
		tenantID, skipEnrolled.Subscription.ID).Scan(&skippedOccurrenceCount); err != nil {
		t.Fatal(err)
	}
	if skippedOccurrenceCount != 0 {
		t.Fatalf("skipped schedule must not create an occurrence record, got %d", skippedOccurrenceCount)
	}

	// Cancellation terminalizes unfulfilled occurrences atomically with the
	// Pricing-owned subscription transition, but leaves committed orders replayable.
	cancelDueAt := resumedAt.Add(25 * time.Hour)
	cancelDue, err := repository.ListDue(ctx, cancelDueAt, 10)
	if err != nil || len(cancelDue) != 1 || cancelDue[0].SubscriptionID != skipEnrolled.Subscription.ID {
		t.Fatalf("due schedule for cancellation test: %#v %v", cancelDue, err)
	}
	cancelOccurrence, cancelClaimed, err := repository.ClaimDue(ctx, cancelDue[0], "cancel-worker", cancelDueAt, cancelDueAt.Add(5*time.Minute))
	if err != nil || !cancelClaimed {
		t.Fatalf("claim occurrence before cancellation: %#v claimed=%v err=%v", cancelOccurrence, cancelClaimed, err)
	}
	if _, err = store.CancelServiceSubscription(ctx, customer, skipEnrolled.Subscription.ID,
		"growth-cancel-subscription-"+seedID, "customer requested cancellation"); err != nil {
		t.Fatalf("cancel recurring subscription: %v", err)
	}
	var cancelledStatus, cancelledError, cancelledLeaseOwner string
	if err = pool.QueryRow(ctx, `SELECT status,last_error_code,COALESCE(lease_owner, '') FROM growth_occurrences WHERE id=$1`,
		cancelOccurrence.ID).Scan(&cancelledStatus, &cancelledError, &cancelledLeaseOwner); err != nil {
		t.Fatal(err)
	}
	if cancelledStatus != "terminal_failed" || cancelledError != "subscription_cancelled" || cancelledLeaseOwner != "" {
		t.Fatalf("cancelled occurrence = %q/%q/%q, want terminal_failed/subscription_cancelled/no lease",
			cancelledStatus, cancelledError, cancelledLeaseOwner)
	}
	var cancelledOrderCount int
	if err = pool.QueryRow(ctx, `SELECT COUNT(*) FROM orders WHERE growth_occurrence_id=$1`, cancelOccurrence.ID).Scan(&cancelledOrderCount); err != nil {
		t.Fatal(err)
	}
	if cancelledOrderCount != 0 {
		t.Fatalf("cancelled occurrence created %d orders, want 0", cancelledOrderCount)
	}
	if _, _, err = store.CreateScheduledOrderForSubscriptionOccurrenceWithContext(
		ctx, customer, skipEnrolled.Subscription.ID, cancelOccurrence.ID, "cancel-worker",
		cancelOccurrence.IdempotencyKey, cancelOccurrence.ScheduledAt, resolvedContext,
	); err != ErrGrowthOccurrenceLeaseLost {
		t.Fatalf("cancelled occurrence must not create an order: %v", err)
	}

	// A later address edit invalidates the pinned context for new orders, but
	// the already-created occurrence order remains replayable.
	if _, err = store.ResumeServiceSubscription(ctx, customer, enrolled.Subscription.ID,
		"growth-resume-before-stale-context-"+seedID, "resume for next occurrence"); err != nil {
		t.Fatalf("resume subscription for stale-context test: %v", err)
	}
	staleDueAt := processingNow.Add(24 * time.Hour)
	staleDue, err := repository.ListDue(ctx, staleDueAt, 10)
	if err != nil || len(staleDue) != 1 || staleDue[0].SubscriptionID != enrolled.Subscription.ID {
		t.Fatalf("due schedule for stale-context test: %#v %v", staleDue, err)
	}
	staleOccurrence, staleClaimed, err := repository.ClaimDue(ctx, staleDue[0], "stale-context-worker", staleDueAt, staleDueAt.Add(5*time.Minute))
	if err != nil || !staleClaimed {
		t.Fatalf("claim stale-context occurrence: %#v claimed=%v err=%v", staleOccurrence, staleClaimed, err)
	}
	if _, err = pool.Exec(ctx, `UPDATE customer_addresses SET address_line1='2 Example Street', formatted_address='2 Example Street, Test City', updated_at=now() WHERE id=$1`, addressID); err != nil {
		t.Fatalf("edit saved address after context approval: %v", err)
	}
	if _, err = store.ResolveRecurringFulfillmentContext(ctx, customer, enrolled.Subscription.ID, contextOrder.ID, catalogVersion); err != ErrRecurringFulfillmentContextStale {
		t.Fatalf("edited address must invalidate pinned context, got %v", err)
	}
	if _, _, err = store.CreateScheduledOrderForSubscriptionOccurrenceWithContext(
		ctx, customer, enrolled.Subscription.ID, staleOccurrence.ID, "stale-context-worker",
		staleOccurrence.IdempotencyKey, staleOccurrence.ScheduledAt, resolvedContext,
	); err != ErrRecurringFulfillmentContextStale {
		t.Fatalf("new order must fail closed after context edit, got %v", err)
	}
	if err = repository.MarkFailure(ctx, tenantID, staleOccurrence.ID, "stale-context-worker",
		growth.OccurrenceTerminalFailed, "fulfillment_context_unavailable", nil); err != nil {
		t.Fatalf("mark stale-context occurrence terminal: %v", err)
	}
	replayedAfterEdit, foundAfterEdit, err := store.FindExistingScheduledOrderForOccurrence(
		ctx, customer, enrolled.Subscription.ID, occurrence.ID, occurrence.IdempotencyKey, occurrence.ScheduledAt,
		contextOrder.ID, catalogVersion,
	)
	if err != nil || !foundAfterEdit || replayedAfterEdit.ID != order.ID {
		t.Fatalf("existing occurrence must remain replayable after context edit: %#v found=%v err=%v", replayedAfterEdit, foundAfterEdit, err)
	}
	if _, err = store.CancelServiceSubscription(ctx, customer, enrolled.Subscription.ID,
		"growth-cancel-after-created-order-"+seedID, "customer requested cancellation"); err != nil {
		t.Fatalf("cancel subscription after committed order: %v", err)
	}
	replayedAfterCancel, foundAfterCancel, err := store.FindExistingScheduledOrderForOccurrence(
		ctx, customer, enrolled.Subscription.ID, occurrence.ID, occurrence.IdempotencyKey, occurrence.ScheduledAt,
		contextOrder.ID, catalogVersion,
	)
	if err != nil || !foundAfterCancel || replayedAfterCancel.ID != order.ID {
		t.Fatalf("committed occurrence order must remain replayable after cancellation: %#v found=%v err=%v",
			replayedAfterCancel, foundAfterCancel, err)
	}
}
