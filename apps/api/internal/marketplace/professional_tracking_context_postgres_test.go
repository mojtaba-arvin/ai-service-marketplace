package marketplace

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/consent"
)

func TestGetProfessionalTrackingOrderContextUsesCurrentTenantAssignmentAndLifecycle(t *testing.T) {
	pool, ctx := openProviderMarketTestDB(t)
	for _, name := range []string{
		"015_order_schedule.sql",
		"017_provider_availability.sql",
		"018_dispatch_offers.sql",
		"021_support_cases.sql",
		"023_order_tenant_scope.sql",
		"027_service_form_versions.sql",
		"028_order_service_form_answers.sql",
		"031_operator_action_grants.sql",
		"032_operator_permission_event_integrity.sql",
		"046_support_escalation_workflow.sql",
		"069_purpose_specific_consent.sql",
		"080_dispatch_capacity_controls.sql",
		"085_dispatch_strategies_reassignment.sql",
		"087_dispatch_reassignment_release_guard.sql",
		"088_dispatch_assignment_release_guard.sql",
		"089_order_provider_release_guard.sql",
		"090_order_provider_release_guard_hardening.sql",
		"091_dispatch_ranking_configs.sql",
		"096_order_lifecycle_state_machine.sql",
		"098_professional_tracking.sql",
	} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if err != nil {
			t.Fatalf("read migration %s: %v", name, err)
		}
		if _, err = execMigrationScript(ctx, pool, raw); err != nil {
			t.Fatalf("apply migration %s: %v", name, err)
		}
	}

	store := &Store{DB: pool}
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	tenantID := "tracking-context-tenant-" + suffix
	professional, _, profile := createProviderMarketTestActor(t, ctx, pool, store, tenantID, "+1555", "Tracking professional")
	customerID := "tracking-context-customer-" + suffix
	operatorID := "tracking-context-operator-" + suffix
	supportID := "tracking-context-support-" + suffix
	for i, identityID := range []string{customerID, operatorID, supportID} {
		phone := fmt.Sprintf("+1556%010d", (time.Now().UnixNano()+int64(i))%10_000_000_000)
		if _, err := pool.Exec(ctx, "INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)", identityID, phone); err != nil {
			t.Fatalf("insert identity %s: %v", identityID, err)
		}
	}
	if err := store.EnsureIdentityMembership(ctx, customerID, tenantID, RoleCustomer); err != nil {
		t.Fatalf("create customer membership: %v", err)
	}
	if err := store.EnsureIdentityMembership(ctx, operatorID, tenantID, RoleOperator); err != nil {
		t.Fatalf("create operator membership: %v", err)
	}
	if err := store.EnsureIdentityMembership(ctx, supportID, tenantID, RoleSupport); err != nil {
		t.Fatalf("create support membership: %v", err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO support_agents(tenant_id,identity_id,active) VALUES($1,$2,true)", tenantID, supportID); err != nil {
		t.Fatalf("activate support agent: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO support_agent_action_grants
			(id,tenant_id,identity_id,action,granted_by_identity_id,grant_reason)
		VALUES($1,$2,$3,'support:case:read',$4,'professional tracking integration test')
	`, "tracking-support-action-"+suffix, tenantID, supportID, operatorID); err != nil {
		t.Fatalf("grant support case read action: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE provider_profiles
		SET active=true,verified_at=now(),verified_by_identity_id=$2,updated_at=now()
		WHERE id=$1
	`, profile.ID, operatorID); err != nil {
		t.Fatalf("activate and verify provider profile: %v", err)
	}
	marketCode := createProviderMarketTestMarket(t, ctx, pool, true)
	orderID := "tracking-context-order-" + suffix
	scheduledAt := time.Now().UTC().Add(2 * time.Hour).Truncate(time.Minute)
	if _, err := pool.Exec(ctx, `
		INSERT INTO orders
			(id,customer_id,idempotency_key,amount_minor,currency,status,tenant_id,scheduled_at,
			 country_code,region_code,city_code,area_code)
		VALUES($1,$2,$3,1200,'USD','requested',$4,$5,$6,'muscat','muscat-city','al-khuwair')
	`, orderID, customerID, orderID, tenantID, scheduledAt, marketCode); err != nil {
		t.Fatalf("insert scheduled order: %v", err)
	}

	now := time.Now().UTC()
	roundID := "tracking-context-round-" + suffix
	offerID := "tracking-context-offer-" + suffix
	assignmentID := "tracking-context-assignment-" + suffix
	if _, err := pool.Exec(ctx, `
		INSERT INTO dispatch_rounds(id,order_id,round_no,fanout_limit,offer_count,expires_at,created_by_identity_id)
		VALUES($1,$2,1,1,1,$3,$4)
	`, roundID, orderID, now.Add(3*time.Hour), operatorID); err != nil {
		t.Fatalf("insert dispatch round: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO dispatch_offers(id,round_id,order_id,provider_id,start_at,end_at,timezone,status,expires_at,offered_at)
		VALUES($1,$2,$3,$4,$5,$6,'UTC','offered',$7,$8)
	`, offerID, roundID, orderID, profile.ID, scheduledAt, scheduledAt.Add(time.Hour), scheduledAt.Add(-time.Minute), now); err != nil {
		t.Fatalf("insert dispatch offer: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE dispatch_offers SET status='accepted',decided_at=now() WHERE id=$1", offerID); err != nil {
		t.Fatalf("accept dispatch offer: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO dispatch_assignments(id,order_id,provider_id,offer_id)
		VALUES($1,$2,$3,$4)
	`, assignmentID, orderID, profile.ID, offerID); err != nil {
		t.Fatalf("insert dispatch assignment: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE orders SET assigned_provider_id=$2 WHERE id=$1", orderID, profile.ID); err != nil {
		t.Fatalf("bind accepted provider to order: %v", err)
	}

	customer := Actor{SubjectID: customerID, TenantID: tenantID, Role: RoleCustomer}
	operator := Actor{SubjectID: operatorID, TenantID: tenantID, Role: RoleOperator}
	professionalActor := Actor{SubjectID: professional.SubjectID, TenantID: tenantID, Role: RoleProfessional}
	if _, err := pool.Exec(ctx, `
		INSERT INTO operator_action_grants
			(id,identity_id,tenant_id,action,granted_by_kind,grant_reason)
		VALUES($1,$2,$3,$4,'system_bootstrap','professional tracking support integration test')
	`, "tracking-operator-grant-"+suffix, operatorID, tenantID, string(ActionProfessionalTrackingSupportGrant)); err != nil {
		t.Fatalf("bootstrap scoped operator grant: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO operator_action_grants
			(id,identity_id,tenant_id,action,granted_by_kind,grant_reason)
		VALUES($1,$2,$3,$4,'system_bootstrap','dispatch assignment release integration test')
	`, "tracking-order-assign-grant-"+suffix, operatorID, tenantID, string(ActionOrderAssign)); err != nil {
		t.Fatalf("bootstrap order assignment permission: %v", err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	transitions := []struct {
		actor Actor
		from  OrderLifecycleState
		to    OrderLifecycleState
		code  string
	}{
		{customer, OrderLifecycleRequested, OrderLifecycleRequested, "order_created"},
		{operator, OrderLifecycleRequested, OrderLifecycleMatching, "dispatch_matching_started"},
		{operator, OrderLifecycleMatching, OrderLifecycleOffered, "dispatch_offers_created"},
		{professionalActor, OrderLifecycleOffered, OrderLifecycleAccepted, "provider_offer_accepted"},
		{professionalActor, OrderLifecycleAccepted, OrderLifecycleEnRoute, "professional_en_route"},
	}
	for _, transition := range transitions {
		if err = recordOrderLifecycleTransitionTx(ctx, tx, transition.actor, orderID, transition.from, transition.to, transition.code); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatalf("record lifecycle transition %s -> %s: %v", transition.from, transition.to, err)
		}
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatalf("commit lifecycle transitions: %v", err)
	}

	trackingNow := time.Now().UTC()
	trackingPolicy := validProfessionalTrackingPolicy()
	trackingPolicy.MarketCode = marketCode
	trackingPolicy.Locale = "en"
	registry, err := consent.NewRegistry([]consent.Policy{{
		Scope: consent.Scope{
			TenantID: tenantID,
			MarketID: marketCode,
			Locale: "en",
			Purpose: consent.PurposeProfessionalLocationTracking,
		},
		Version: trackingPolicy.Version,
		DocumentSHA256: strings.Repeat("a", 64),
		Status: consent.PolicyPublished,
		Current: true,
		PublishedAt: trackingNow.Add(-time.Hour),
	}}, trackingNow)
	if err != nil {
		t.Fatalf("create professional tracking consent registry: %v", err)
	}
	consentService := consent.Service{
		Policies: registry,
		Repository: consent.NewPostgresRepository(pool),
		Now: func() time.Time { return trackingNow },
	}
	consentGrant, replayedConsent, err := consentService.Grant(ctx,
		consent.Actor{TenantID: tenantID, IdentityID: professional.SubjectID},
		consent.GrantCommand{
			MarketID: marketCode,
			Locale: "en",
			Purpose: consent.PurposeProfessionalLocationTracking,
			PolicyVersion: trackingPolicy.Version,
			IdempotencyKey: "tracking-consent-grant-0001",
		})
	if err != nil || replayedConsent || consentGrant.ID == "" {
		t.Fatalf("grant professional tracking consent: grant=%#v replayed=%v err=%v", consentGrant, replayedConsent, err)
	}
	cipher, err := NewAESGCMProfessionalTrackingCipher(
		"key-v1",
		map[string][]byte{"key-v1": bytes.Repeat([]byte{0x41}, 32)},
		bytes.Repeat([]byte{0x42}, 32),
	)
	if err != nil {
		t.Fatalf("create tracking cipher: %v", err)
	}
	point := validProfessionalLocationPoint(trackingNow)
	idempotencyKey := "tracking-location-idempotency-0001"
	saved, replayed, err := store.SaveProfessionalTrackingLocationUpdate(
		ctx, professionalActor, orderID, idempotencyKey, point, trackingPolicy, cipher, &consentService,
	)
	if err != nil || replayed || saved.ID == "" {
		t.Fatalf("persist professional location: update=%#v replayed=%v err=%v", saved, replayed, err)
	}
	replayedUpdate, replayed, err := store.SaveProfessionalTrackingLocationUpdate(
		ctx, professionalActor, orderID, idempotencyKey, point, trackingPolicy, cipher, &consentService,
	)
	if err != nil || !replayed || replayedUpdate.ID != saved.ID {
		t.Fatalf("idempotent location replay: update=%#v replayed=%v err=%v", replayedUpdate, replayed, err)
	}
	view, err := store.ReadProfessionalTrackingLocation(ctx, customer, orderID, "", trackingPolicy, cipher, &consentService)
	if err != nil {
		t.Fatalf("read current location as assigned customer: %v", err)
	}
	if view.Latitude != point.Latitude || view.Longitude != point.Longitude {
		t.Fatalf("decrypted participant view = %#v, want point %#v", view, point)
	}
	var encrypted []byte
	if err = pool.QueryRow(ctx, "SELECT ciphertext FROM professional_location_updates WHERE id=$1", saved.ID).Scan(&encrypted); err != nil {
		t.Fatalf("read encrypted location bytes: %v", err)
	}
	if len(encrypted) == 0 || bytes.Contains(encrypted, []byte("23.588")) {
		t.Fatalf("stored location is empty or contains plaintext coordinates: %x", encrypted)
	}

	supportExpiresAt := time.Now().UTC().Add(10 * time.Minute)
	supportGrant, supportReplay, err := store.GrantProfessionalTrackingSupportAccess(
		ctx, operator, orderID, supportID, "support_case_investigation",
		"tracking-support-grant-0001", supportExpiresAt, trackingPolicy,
	)
	if err != nil || supportReplay || supportGrant.ID == "" {
		t.Fatalf("grant scoped support access: grant=%#v replayed=%v err=%v", supportGrant, supportReplay, err)
	}
	supportReplayGrant, supportReplay, err := store.GrantProfessionalTrackingSupportAccess(
		ctx, operator, orderID, supportID, "support_case_investigation",
		"tracking-support-grant-0001", supportExpiresAt, trackingPolicy,
	)
	if err != nil || !supportReplay || supportReplayGrant.ID != supportGrant.ID {
		t.Fatalf("support grant idempotent replay: grant=%#v replayed=%v err=%v", supportReplayGrant, supportReplay, err)
	}
	supportActor := Actor{SubjectID: supportID, TenantID: tenantID, Role: RoleSupport}
	supportView, err := store.ReadProfessionalTrackingLocation(ctx, supportActor, orderID, supportGrant.ID, trackingPolicy, cipher, &consentService)
	if err != nil || supportView.Latitude != point.Latitude || supportView.Longitude != point.Longitude {
		t.Fatalf("authorized support read: view=%#v err=%v", supportView, err)
	}
	revokedGrant, err := store.RevokeProfessionalTrackingSupportAccess(ctx, operator, orderID, supportGrant.ID, "support_case_closed")
	if err != nil || revokedGrant.RevokedAt == nil || revokedGrant.RevokedByIdentityID == nil || *revokedGrant.RevokedByIdentityID != operatorID {
		t.Fatalf("revoke support access: grant=%#v err=%v", revokedGrant, err)
	}
	if _, err = store.ReadProfessionalTrackingLocation(ctx, supportActor, orderID, supportGrant.ID, trackingPolicy, cipher, &consentService); !errors.Is(err, ErrProfessionalTrackingAccessDenied) {
		t.Fatalf("support read after revocation error = %v, want ErrProfessionalTrackingAccessDenied", err)
	}

	if _, _, err = consentService.Revoke(ctx,
		consent.Actor{TenantID: tenantID, IdentityID: professional.SubjectID},
		consent.RevokeCommand{
			MarketID: marketCode,
			Locale: "en",
			Purpose: consent.PurposeProfessionalLocationTracking,
			ConsentID: consentGrant.ID,
			Reason: "professional_withdrew",
			IdempotencyKey: "tracking-consent-revoke-0001",
		}); err != nil {
		t.Fatalf("revoke professional tracking consent: %v", err)
	}
	if _, err = store.ReadProfessionalTrackingLocation(ctx, customer, orderID, "", trackingPolicy, cipher, &consentService); !errors.Is(err, consent.ErrConsentRequired) {
		t.Fatalf("read after consent revocation error = %v, want consent.ErrConsentRequired", err)
	}

	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = recordOrderLifecycleTransitionTx(ctx, tx, professionalActor, orderID,
		OrderLifecycleEnRoute, OrderLifecycleArrived, "professional_arrived"); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("record arrival lifecycle transition: %v", err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatalf("commit arrival lifecycle transition: %v", err)
	}

	result, err := store.GetProfessionalTrackingOrderContext(ctx, tenantID, orderID)
	if err != nil {
		t.Fatalf("resolve current professional tracking context: %v", err)
	}
	if result.TenantID != tenantID || result.OrderID != orderID ||
		result.CustomerIdentityID != customerID || result.AssignedProviderID != profile.ID ||
		result.ProfessionalIdentityID != professional.SubjectID || result.AssignmentID != assignmentID {
		t.Fatalf("tracking context ownership mismatch: %#v", result)
	}
	if result.State != OrderLifecycleArrived || result.MarketCode != marketCode ||
		result.Locale != "en" || result.MarketTimezone != "UTC" || result.TrafficClass != "test" ||
		result.RegionKey != "muscat/muscat-city/al-khuwair" {
		t.Fatalf("tracking context dimensions mismatch: %#v", result)
	}
	if result.ScheduledAt.IsZero() || result.EnRouteAt == nil || result.ArrivedAt == nil ||
		result.ArrivedAt.Before(*result.EnRouteAt) || result.AssignmentCreatedAt.IsZero() {
		t.Fatalf("tracking context lifecycle timestamps are incomplete: %#v", result)
	}
	if _, err = store.GetProfessionalTrackingOrderContext(ctx, "another-tenant-"+suffix, orderID); err != ErrOrderNotFound {
		t.Fatalf("cross-tenant tracking context error = %v, want ErrOrderNotFound", err)
	}

	// A second accepted assignment is released concurrently with a tracking
	// context read. The read's order-row lock must serialize with reassignment.
	releaseOrderID := "tracking-release-order-" + suffix
	releaseScheduledAt := time.Now().UTC().Add(5 * time.Hour).Truncate(time.Minute)
	if _, err = pool.Exec(ctx, `
		INSERT INTO orders
			(id,customer_id,idempotency_key,amount_minor,currency,status,tenant_id,scheduled_at,
			 country_code,region_code,city_code,area_code)
		VALUES($1,$2,$3,1200,'USD','requested',$4,$5,$6,'muscat','muscat-city','al-khuwair')
	`, releaseOrderID, customerID, releaseOrderID, tenantID, releaseScheduledAt, marketCode); err != nil {
		t.Fatalf("insert release-race order: %v", err)
	}
	releaseRoundID := "tracking-release-round-" + suffix
	releaseOfferID := "tracking-release-offer-" + suffix
	releaseAssignmentID := "tracking-release-assignment-" + suffix
	releaseBookingID := "tracking-release-booking-" + suffix
	releaseNow := time.Now().UTC()
	if _, err = pool.Exec(ctx, `
		INSERT INTO dispatch_rounds(id,order_id,round_no,fanout_limit,offer_count,expires_at,created_by_identity_id)
		VALUES($1,$2,1,1,1,$3,$4)
	`, releaseRoundID, releaseOrderID, releaseNow.Add(7*time.Hour), operatorID); err != nil {
		t.Fatalf("insert release-race dispatch round: %v", err)
	}
	if _, err = pool.Exec(ctx, `
		INSERT INTO dispatch_offers
			(id,round_id,order_id,provider_id,start_at,end_at,timezone,status,expires_at,offered_at)
		VALUES($1,$2,$3,$4,$5,$6,'UTC','offered',$7,$8)
	`, releaseOfferID, releaseRoundID, releaseOrderID, profile.ID, releaseScheduledAt,
		releaseScheduledAt.Add(time.Hour), releaseScheduledAt.Add(-time.Minute), releaseNow); err != nil {
		t.Fatalf("insert release-race dispatch offer: %v", err)
	}
	if _, err = pool.Exec(ctx, "UPDATE dispatch_offers SET status='accepted',decided_at=now() WHERE id=$1", releaseOfferID); err != nil {
		t.Fatalf("accept release-race dispatch offer: %v", err)
	}
	if _, err = pool.Exec(ctx, `
		INSERT INTO dispatch_assignments(id,order_id,provider_id,offer_id)
		VALUES($1,$2,$3,$4)
	`, releaseAssignmentID, releaseOrderID, profile.ID, releaseOfferID); err != nil {
		t.Fatalf("insert release-race assignment: %v", err)
	}
	if _, err = pool.Exec(ctx, "UPDATE orders SET assigned_provider_id=$2 WHERE id=$1", releaseOrderID, profile.ID); err != nil {
		t.Fatalf("bind release-race provider: %v", err)
	}
	if _, err = pool.Exec(ctx, `
		INSERT INTO provider_bookings(id,provider_id,order_id,start_at,end_at,timezone,status,created_by_identity_id)
		VALUES($1,$2,$3,$4,$5,'UTC','booked',$6)
	`, releaseBookingID, profile.ID, releaseOrderID, releaseScheduledAt,
		releaseScheduledAt.Add(time.Hour), operatorID); err != nil {
		t.Fatalf("insert release-race provider booking: %v", err)
	}
	releaseTransitions := []struct {
		actor Actor
		from  OrderLifecycleState
		to    OrderLifecycleState
		code  string
	}{
		{customer, OrderLifecycleRequested, OrderLifecycleRequested, "order_created"},
		{operator, OrderLifecycleRequested, OrderLifecycleMatching, "dispatch_matching_started"},
		{operator, OrderLifecycleMatching, OrderLifecycleOffered, "dispatch_offers_created"},
		{professionalActor, OrderLifecycleOffered, OrderLifecycleAccepted, "provider_offer_accepted"},
	}
	releaseTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, transition := range releaseTransitions {
		if err = recordOrderLifecycleTransitionTx(ctx, releaseTx, transition.actor, releaseOrderID, transition.from, transition.to, transition.code); err != nil {
			_ = releaseTx.Rollback(ctx)
			t.Fatalf("record release-race lifecycle transition %s -> %s: %v", transition.from, transition.to, err)
		}
	}
	if err = releaseTx.Commit(ctx); err != nil {
		t.Fatalf("commit release-race lifecycle transitions: %v", err)
	}
	if _, err = pool.Exec(ctx, "UPDATE orders SET status='accepted' WHERE id=$1", releaseOrderID); err != nil {
		t.Fatalf("mark release-race order accepted: %v", err)
	}

	lockTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lockTx.Rollback(ctx)
	lockedContext, err := store.GetProfessionalTrackingOrderContextTx(ctx, lockTx, tenantID, releaseOrderID, true)
	if err != nil || lockedContext.AssignmentID != releaseAssignmentID {
		t.Fatalf("lock current assignment context: context=%#v err=%v", lockedContext, err)
	}
	type releaseResult struct {
		release DispatchAssignmentRelease
		err     error
	}
	releaseStarted := make(chan struct{})
	releaseDone := make(chan releaseResult, 1)
	go func() {
		close(releaseStarted)
		release, releaseErr := store.ReleaseDispatchAssignment(ctx, operator, releaseOrderID, "delay", "tracking context assignment lock race")
		releaseDone <- releaseResult{release: release, err: releaseErr}
	}()
	<-releaseStarted
	select {
	case result := <-releaseDone:
		t.Fatalf("assignment release bypassed the tracking context row lock: release=%#v err=%v", result.release, result.err)
	case <-time.After(100 * time.Millisecond):
	}
	if err = lockTx.Commit(ctx); err != nil {
		t.Fatalf("release tracking context row lock: %v", err)
	}
	select {
	case result := <-releaseDone:
		if result.err != nil || result.release.AssignmentID != releaseAssignmentID || result.release.OrderID != releaseOrderID {
			t.Fatalf("release assignment after context lock: release=%#v err=%v", result.release, result.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("assignment release did not proceed after tracking context lock was released")
	}
	if _, err = store.GetProfessionalTrackingOrderContext(ctx, tenantID, releaseOrderID); err != ErrOrderNotFound {
		t.Fatalf("released assignment remained visible to tracking context: %v", err)
	}
}
