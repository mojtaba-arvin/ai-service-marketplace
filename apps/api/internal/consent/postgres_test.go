package consent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func newConsentPostgresTestPool(t *testing.T) (*pgxpool.Pool, context.Context) {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		cancel()
		t.Fatalf("connect test database: %v", err)
	}
	schema := fmt.Sprintf("consent_test_%d", time.Now().UnixNano())
	quotedSchema := pgx.Identifier{schema}.Sanitize()
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+quotedSchema); err != nil {
		admin.Close()
		cancel()
		t.Fatalf("create isolated schema: %v", err)
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		admin.Exec(context.Background(), "DROP SCHEMA "+quotedSchema+" CASCADE")
		admin.Close()
		cancel()
		t.Fatalf("parse test database config: %v", err)
	}
	if config.ConnConfig.RuntimeParams == nil {
		config.ConnConfig.RuntimeParams = make(map[string]string)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		admin.Exec(context.Background(), "DROP SCHEMA "+quotedSchema+" CASCADE")
		admin.Close()
		cancel()
		t.Fatalf("connect isolated schema: %v", err)
	}
	for _, name := range []string{
		"001_walking_skeleton.sql",
		"002_identity.sql",
		"022_identity_memberships.sql",
		"031_operator_action_grants.sql",
		"032_operator_permission_event_integrity.sql",
		"052_identity_membership_lifecycle.sql",
		"069_purpose_specific_consent.sql",
		"098_professional_tracking.sql",
		"104_order_contact_relay.sql",
	} {
		script, readErr := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if readErr != nil {
			t.Fatalf("read migration %s: %v", name, readErr)
		}
		if _, err = pool.Exec(ctx, string(script), pgx.QueryExecModeSimpleProtocol); err != nil {
			t.Fatalf("apply migration %s: %v", name, err)
		}
	}
	t.Cleanup(func() {
		pool.Close()
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		_, _ = admin.Exec(cleanupCtx, "DROP SCHEMA "+quotedSchema+" CASCADE")
		admin.Close()
		cancel()
	})
	return pool, ctx
}

func seedConsentCustomer(t *testing.T, pool *pgxpool.Pool, ctx context.Context, identityID, tenantID, membershipID string) {
	t.Helper()
	phone := fmt.Sprintf("+1555%010d", time.Now().UnixNano()%10_000_000_000)
	if _, err := pool.Exec(ctx, `
		INSERT INTO phone_identities(id, phone_e164) VALUES($1,$2)
	`, identityID, phone); err != nil {
		t.Fatalf("insert phone identity: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO identity_memberships(id, identity_id, tenant_id, role)
		VALUES($1,$2,$3,'customer')
	`, membershipID, identityID, tenantID); err != nil {
		t.Fatalf("insert customer membership: %v", err)
	}
}

func seedConsentProfessional(t *testing.T, pool *pgxpool.Pool, ctx context.Context, identityID, tenantID, membershipID string) {
	t.Helper()
	phone := fmt.Sprintf("+1555%010d", time.Now().UnixNano()%10_000_000_000)
	if _, err := pool.Exec(ctx, `
		INSERT INTO phone_identities(id, phone_e164) VALUES($1,$2)
	`, identityID, phone); err != nil {
		t.Fatalf("insert professional phone identity: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO identity_memberships(id, identity_id, tenant_id, role)
		VALUES($1,$2,$3,'professional')
	`, membershipID, identityID, tenantID); err != nil {
		t.Fatalf("insert professional membership: %v", err)
	}
}

func postgresGrant(scope Scope, subjectID string, now time.Time, version, digest string) Consent {
	return Consent{
		TenantID: scope.TenantID, SubjectID: subjectID, MarketID: scope.MarketID,
		Locale: scope.Locale, Purpose: scope.Purpose, PolicyVersion: version,
		PolicyPublishedAt: now.Add(-time.Hour), DocumentSHA256: digest,
		GrantActorID: subjectID, GrantSource: GrantSourceCustomerExplicit, GrantedAt: now,
	}
}

func TestPostgresRepositoryProfessionalContactRelayConsentGrant(t *testing.T) {
	pool, ctx := newConsentPostgresTestPool(t)
	seedConsentProfessional(t, pool, ctx, "professional-relay-1", "tenant-1", "membership-professional-relay-1")
	repository := NewPostgresRepository(pool)
	scope := Scope{TenantID: "tenant-1", MarketID: "OM", Locale: "en-OM", Purpose: PurposeOrderContactRelayProfessional}
	now := time.Now().UTC().Truncate(time.Microsecond)
	grant := Consent{
		TenantID: scope.TenantID, SubjectID: "professional-relay-1",
		MarketID: scope.MarketID, Locale: scope.Locale, Purpose: scope.Purpose,
		PolicyVersion: "relay-professional-v1", PolicyPublishedAt: now.Add(-time.Hour),
		DocumentSHA256: strings.Repeat("c", 64),
		GrantActorID: "professional-relay-1", GrantSource: GrantSourceProfessionalExplicit,
		GrantedAt: now,
	}
	created, replayed, err := repository.Grant(ctx, grant, "professional-relay-grant-1", strings.Repeat("d", 64))
	if err != nil || replayed || created.ID == "" {
		t.Fatalf("professional relay consent grant = %#v replayed=%v err=%v", created, replayed, err)
	}
	current, err := repository.Current(ctx, scope, "professional-relay-1")
	if err != nil || current.ID != created.ID || current.GrantSource != GrantSourceProfessionalExplicit {
		t.Fatalf("professional relay consent current grant = %#v err=%v", current, err)
	}
}

func TestPostgresRepositoryRejectsCustomerGrantForProfessionalContactRelay(t *testing.T) {
	pool, ctx := newConsentPostgresTestPool(t)
	seedConsentCustomer(t, pool, ctx, "customer-relay-1", "tenant-1", "membership-customer-relay-1")
	repository := NewPostgresRepository(pool)
	scope := Scope{TenantID: "tenant-1", MarketID: "OM", Locale: "en-OM", Purpose: PurposeOrderContactRelayProfessional}
	now := time.Now().UTC().Truncate(time.Microsecond)
	grant := Consent{
		TenantID: scope.TenantID, SubjectID: "customer-relay-1",
		MarketID: scope.MarketID, Locale: scope.Locale, Purpose: scope.Purpose,
		PolicyVersion: "relay-professional-v1", PolicyPublishedAt: now.Add(-time.Hour),
		DocumentSHA256: strings.Repeat("e", 64),
		GrantActorID: "customer-relay-1", GrantSource: GrantSourceProfessionalExplicit,
		GrantedAt: now,
	}
	if _, _, err := repository.Grant(ctx, grant, "professional-relay-invalid-grant", strings.Repeat("f", 64)); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("customer membership must not grant professional relay consent: %v", err)
	}
}

func TestPostgresRepositoryGrantRevokeAndImmutableAudit(t *testing.T) {
	pool, ctx := newConsentPostgresTestPool(t)
	seedConsentCustomer(t, pool, ctx, "customer-1", "tenant-1", "membership-1")
	repository := NewPostgresRepository(pool)
	scope := Scope{TenantID: "tenant-1", MarketID: "OM", Locale: "en-OM", Purpose: "recurring_service_scheduling"}
	now := time.Now().UTC().Truncate(time.Microsecond)
	grant := postgresGrant(scope, "customer-1", now, "v1", strings.Repeat("a", 64))
	hash := strings.Repeat("1", 64)

	first, replayed, err := repository.Grant(ctx, grant, "grant-key-0001", hash)
	if err != nil || replayed || first.ID == "" {
		t.Fatalf("first Grant() = %#v replayed=%v err=%v", first, replayed, err)
	}
	replay, replayed, err := repository.Grant(ctx, grant, "grant-key-0001", hash)
	if err != nil || !replayed || replay.ID != first.ID {
		t.Fatalf("Grant replay = %#v replayed=%v err=%v", replay, replayed, err)
	}
	if _, _, err = repository.Grant(ctx, grant, "grant-key-0001", strings.Repeat("2", 64)); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed grant payload reused idempotency key: %v", err)
	}

	current, err := repository.Current(ctx, scope, "customer-1")
	if err != nil || current.ID != first.ID || current.RevokedAt != nil {
		t.Fatalf("Current() = %#v err=%v", current, err)
	}
	events, err := repository.Events(ctx, scope, "customer-1")
	if err != nil || len(events) != 1 || events[0].Action != EventGranted ||
		events[0].PolicyVersion != "v1" || events[0].DocumentSHA256 != strings.Repeat("a", 64) {
		t.Fatalf("grant audit events = %#v err=%v", events, err)
	}

	revokeAt := now.Add(time.Minute)
	revokeHash := strings.Repeat("3", 64)
	revoked, replayed, err := repository.Revoke(ctx, scope, "customer-1", first.ID, "customer-1",
		"customer withdrew consent", revokeAt, "revoke-key-0001", revokeHash)
	if err != nil || replayed || revoked.RevokedAt == nil || revoked.RevokedBy != "customer-1" {
		t.Fatalf("Revoke() = %#v replayed=%v err=%v", revoked, replayed, err)
	}
	replay, replayed, err = repository.Revoke(ctx, scope, "customer-1", first.ID, "customer-1",
		"customer withdrew consent", revokeAt, "revoke-key-0001", revokeHash)
	if err != nil || !replayed || replay.ID != first.ID {
		t.Fatalf("Revoke replay = %#v replayed=%v err=%v", replay, replayed, err)
	}
	if _, _, err = repository.Revoke(ctx, scope, "customer-1", first.ID, "customer-1",
		"changed reason", revokeAt, "revoke-key-0001", strings.Repeat("4", 64)); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed revoke payload reused idempotency key: %v", err)
	}

	current, err = repository.Current(ctx, scope, "customer-1")
	if err != nil || current.RevokedAt == nil || current.RevocationReason != "customer withdrew consent" {
		t.Fatalf("revoked Current() = %#v err=%v", current, err)
	}
	events, err = repository.Events(ctx, scope, "customer-1")
	if err != nil || len(events) != 2 || events[0].Action != EventGranted || events[1].Action != EventRevoked ||
		events[1].Reason != "customer withdrew consent" {
		t.Fatalf("grant/revocation audit history = %#v err=%v", events, err)
	}

	otherTenant := scope
	otherTenant.TenantID = "tenant-2"
	if _, err = repository.Current(ctx, otherTenant, "customer-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-tenant Current() returned data: %v", err)
	}
	if _, _, err = repository.Revoke(ctx, scope, "customer-2", first.ID, "customer-2",
		"not the subject", revokeAt.Add(time.Minute), "revoke-key-0002", strings.Repeat("5", 64)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another subject revoked the consent: %v", err)
	}

	if _, err = pool.Exec(ctx, "UPDATE consent_events SET reason='tampered' WHERE id=$1", events[0].ID); err == nil {
		t.Fatal("consent event UPDATE was not rejected")
	}
	if _, err = pool.Exec(ctx, "DELETE FROM consent_events WHERE id=$1", events[0].ID); err == nil {
		t.Fatal("consent event DELETE was not rejected")
	}
	if _, err = pool.Exec(ctx, "TRUNCATE consent_events"); err == nil {
		t.Fatal("consent event TRUNCATE was not rejected")
	}
	if _, err = pool.Exec(ctx, `
		UPDATE consent_grants
		SET revoked_at=$1, revoked_by_identity_id=$2, revocation_reason=$3
		WHERE id=$4
	`, revokeAt, "customer-1", "unaudited", first.ID); err == nil {
		t.Fatal("consent grant revocation without a matching audit event was not rejected")
	}
	if _, err = pool.Exec(ctx, `
		INSERT INTO consent_grants
			(id, tenant_id, subject_identity_id, subject_membership_id, market_id, locale, purpose,
			 policy_version, policy_published_at, document_sha256, grant_actor_identity_id,
			 grant_source, granted_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,'customer_explicit',$12)
	`, "unlogged-consent-1", "tenant-1", "customer-1", "membership-1", "OM", "en-OM",
		"marketing", "v1", now.Add(-time.Hour), strings.Repeat("c", 64), "customer-1", now); err == nil {
		t.Fatal("consent grant projection without a matching audit event was not rejected")
	}
	if _, err = pool.Exec(ctx, `
		INSERT INTO consent_events
			(id, consent_id, tenant_id, subject_identity_id, market_id, locale, purpose,
			 policy_version, policy_published_at, document_sha256, action, actor_identity_id,
			 source, reason, idempotency_key, request_sha256, created_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'granted',$4,'customer_explicit',NULL,$11,$12,$13)
	`, "unmatched-event-1", first.ID, "tenant-1", "customer-1", "OM", "en-OM",
		scope.Purpose, "v2", now.Add(-time.Hour), strings.Repeat("b", 64),
		"unmatched-event-key", strings.Repeat("8", 64), now); err == nil {
		t.Fatal("consent audit event with mismatched policy provenance was not rejected")
	}
	if _, err = pool.Exec(ctx, "UPDATE consent_grants SET policy_version='tampered' WHERE id=$1", first.ID); err == nil {
		t.Fatal("consent grant provenance UPDATE was not rejected")
	}
	if _, err = pool.Exec(ctx, "DELETE FROM consent_grants WHERE id=$1", first.ID); err == nil {
		t.Fatal("consent grant DELETE was not rejected")
	}
	if _, err = pool.Exec(ctx, "TRUNCATE consent_grants"); err == nil {
		t.Fatal("consent grant TRUNCATE was not rejected")
	}
}

func TestPostgresRepositoryConcurrentGrantAndRevokeReplay(t *testing.T) {
	pool, ctx := newConsentPostgresTestPool(t)
	seedConsentCustomer(t, pool, ctx, "customer-1", "tenant-1", "membership-1")
	repository := NewPostgresRepository(pool)
	scope := Scope{TenantID: "tenant-1", MarketID: "OM", Locale: "en-OM", Purpose: "recurring_service_scheduling"}
	now := time.Now().UTC().Truncate(time.Microsecond)
	grant := postgresGrant(scope, "customer-1", now, "v1", strings.Repeat("a", 64))
	hash := strings.Repeat("6", 64)

	type grantResult struct {
		consent Consent
		replayed bool
		err error
	}
	results := make(chan grantResult, 2)
	var group sync.WaitGroup
	for i := 0; i < 2; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			value, replayed, err := repository.Grant(ctx, grant, "grant-key-0002", hash)
			results <- grantResult{consent: value, replayed: replayed, err: err}
		}()
	}
	group.Wait()
	close(results)
	var grantID string
	replayCount := 0
	for result := range results {
		if result.err != nil {
			t.Fatalf("concurrent Grant() failed: %v", result.err)
		}
		if grantID == "" {
			grantID = result.consent.ID
		}
		if result.consent.ID != grantID {
			t.Fatalf("concurrent grant produced multiple records: %s / %s", grantID, result.consent.ID)
		}
		if result.replayed {
			replayCount++
		}
	}
	if replayCount != 1 {
		t.Fatalf("expected one idempotent replay, got %d", replayCount)
	}

	revokeAt := now.Add(time.Minute)
	revokeHash := strings.Repeat("7", 64)
	revokeResults := make(chan grantResult, 2)
	for i := 0; i < 2; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			value, replayed, err := repository.Revoke(ctx, scope, "customer-1", grantID, "customer-1",
				"customer withdrew consent", revokeAt, "revoke-key-0003", revokeHash)
			revokeResults <- grantResult{consent: value, replayed: replayed, err: err}
		}()
	}
	group.Wait()
	close(revokeResults)
	replayCount = 0
	for result := range revokeResults {
		if result.err != nil {
			t.Fatalf("concurrent Revoke() failed: %v", result.err)
		}
		if result.consent.ID != grantID || result.consent.RevokedAt == nil {
			t.Fatalf("concurrent revocation returned invalid projection: %#v", result.consent)
		}
		if result.replayed {
			replayCount++
		}
	}
	if replayCount != 1 {
		t.Fatalf("expected one idempotent revocation replay, got %d", replayCount)
	}
}


func TestPostgresServiceEnforcesPolicyRotationAndRevokesAfterRetirement(t *testing.T) {
	pool, ctx := newConsentPostgresTestPool(t)
	seedConsentCustomer(t, pool, ctx, "customer-1", "tenant-1", "membership-1")
	repository := NewPostgresRepository(pool)
	scope := Scope{TenantID: "tenant-1", MarketID: "OM", Locale: "en-OM", Purpose: "recurring_service_scheduling"}
	now := time.Now().UTC().Truncate(time.Microsecond)
	actor := Actor{TenantID: "tenant-1", IdentityID: "customer-1"}

	policyV1 := Policy{Scope: scope, Version: "v1", DocumentSHA256: strings.Repeat("a", 64),
		Status: PolicyPublished, Current: true, PublishedAt: now.Add(-time.Hour)}
	registryV1, err := NewRegistry([]Policy{policyV1}, now)
	if err != nil {
		t.Fatal(err)
	}
	serviceV1 := Service{Policies: registryV1, Repository: repository, Now: func() time.Time { return now }}
	grantV1, replayed, err := serviceV1.Grant(ctx, actor, GrantCommand{MarketID: scope.MarketID,
		Locale: scope.Locale, Purpose: scope.Purpose, PolicyVersion: "v1", IdempotencyKey: "service-grant-v1"})
	if err != nil || replayed {
		t.Fatalf("v1 grant = %#v replayed=%v err=%v", grantV1, replayed, err)
	}
	if _, err = serviceV1.Require(ctx, scope, actor.IdentityID); err != nil {
		t.Fatalf("current v1 consent was not accepted: %v", err)
	}

	publishedV2At := now.Add(30 * time.Second)
	nowV2 := now.Add(time.Minute)
	policyV2 := Policy{Scope: scope, Version: "v2", DocumentSHA256: strings.Repeat("b", 64),
		Status: PolicyPublished, Current: true, PublishedAt: publishedV2At}
	registryV2, err := NewRegistry([]Policy{policyV2}, nowV2)
	if err != nil {
		t.Fatal(err)
	}
	serviceV2 := Service{Policies: registryV2, Repository: repository, Now: func() time.Time { return nowV2 }}
	if _, err = serviceV2.Require(ctx, scope, actor.IdentityID); !errors.Is(err, ErrConsentRequired) {
		t.Fatalf("v1 grant authorized under v2 policy: %v", err)
	}
	if _, _, err = serviceV2.Grant(ctx, actor, GrantCommand{MarketID: scope.MarketID,
		Locale: scope.Locale, Purpose: scope.Purpose, PolicyVersion: "v1", IdempotencyKey: "stale-policy-key"}); !errors.Is(err, ErrPolicyVersionMismatch) {
		t.Fatalf("stale policy version was accepted: %v", err)
	}
	missingScope := scope
	missingScope.Purpose = "marketing"
	if _, _, err = serviceV2.Grant(ctx, actor, GrantCommand{MarketID: missingScope.MarketID,
		Locale: missingScope.Locale, Purpose: missingScope.Purpose, PolicyVersion: "v1",
		IdempotencyKey: "missing-policy-key"}); !errors.Is(err, ErrPolicyUnavailable) {
		t.Fatalf("unconfigured purpose was accepted: %v", err)
	}
	nonMember := Actor{TenantID: "tenant-1", IdentityID: "customer-2"}
	if _, _, err = serviceV2.Grant(ctx, nonMember, GrantCommand{MarketID: scope.MarketID,
		Locale: scope.Locale, Purpose: scope.Purpose, PolicyVersion: "v2",
		IdempotencyKey: "non-member-grant"}); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("non-member grant was accepted: %v", err)
	}

	grantV2, replayed, err := serviceV2.Grant(ctx, actor, GrantCommand{MarketID: scope.MarketID,
		Locale: scope.Locale, Purpose: scope.Purpose, PolicyVersion: "v2", IdempotencyKey: "service-grant-v2"})
	if err != nil || replayed {
		t.Fatalf("v2 grant = %#v replayed=%v err=%v", grantV2, replayed, err)
	}
	if _, err = serviceV2.Require(ctx, scope, actor.IdentityID); err != nil {
		t.Fatalf("current v2 consent was not accepted: %v", err)
	}

	emptyRegistry, err := NewRegistry(nil, nowV2.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	serviceRetired := Service{Policies: emptyRegistry, Repository: repository,
		Now: func() time.Time { return nowV2.Add(time.Minute) }}
	if _, err = serviceRetired.CurrentPolicy(ctx, scope); !errors.Is(err, ErrPolicyUnavailable) {
		t.Fatalf("retired policy remained available: %v", err)
	}
	revoked, replayed, err := serviceRetired.Revoke(ctx, actor, RevokeCommand{MarketID: scope.MarketID,
		Locale: scope.Locale, Purpose: scope.Purpose, ConsentID: grantV2.ID,
		Reason: "customer withdrew consent", IdempotencyKey: "service-revoke-v2"})
	if err != nil || replayed || revoked.RevokedAt == nil {
		t.Fatalf("revocation after policy retirement = %#v replayed=%v err=%v", revoked, replayed, err)
	}
	if _, err = serviceRetired.Require(ctx, scope, actor.IdentityID); !errors.Is(err, ErrPolicyUnavailable) {
		t.Fatalf("unconfigured policy did not fail closed after revocation: %v", err)
	}
	events, err := repository.Events(ctx, scope, actor.IdentityID)
	if err != nil || len(events) != 3 || events[0].PolicyVersion != "v1" ||
		events[1].PolicyVersion != "v2" || events[2].Action != EventRevoked {
		t.Fatalf("policy rotation audit history = %#v err=%v", events, err)
	}
}

func TestPostgresRepositoryProfessionalTrackingConsentRequiresProfessionalMembership(t *testing.T) {
	pool, ctx := newConsentPostgresTestPool(t)
	seedConsentProfessional(t, pool, ctx, "professional-1", "tenant-1", "professional-membership-1")
	seedConsentCustomer(t, pool, ctx, "customer-1", "tenant-1", "customer-membership-1")
	repository := NewPostgresRepository(pool)
	now := time.Now().UTC().Truncate(time.Microsecond)
	scope := Scope{TenantID: "tenant-1", MarketID: "OM", Locale: "en-OM", Purpose: PurposeProfessionalLocationTracking}

	grant := postgresGrant(scope, "professional-1", now, "location-v1", strings.Repeat("b", 64))
	grant.GrantSource = GrantSourceProfessionalExplicit
	first, replayed, err := repository.Grant(ctx, grant, "professional-location-grant-1", strings.Repeat("6", 64))
	if err != nil || replayed || first.ID == "" || first.GrantSource != GrantSourceProfessionalExplicit {
		t.Fatalf("professional tracking consent grant = %#v replayed=%v err=%v", first, replayed, err)
	}
	current, err := repository.Current(ctx, scope, "professional-1")
	if err != nil || current.ID != first.ID || current.GrantSource != GrantSourceProfessionalExplicit {
		t.Fatalf("professional tracking consent current = %#v err=%v", current, err)
	}

	customerAttempt := postgresGrant(scope, "customer-1", now, "location-v1", strings.Repeat("b", 64))
	customerAttempt.GrantSource = GrantSourceProfessionalExplicit
	if _, _, err = repository.Grant(ctx, customerAttempt, "customer-location-grant-1", strings.Repeat("7", 64)); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("customer membership must not grant professional location consent: %v", err)
	}

	customerPurpose := scope
	customerPurpose.Purpose = "recurring_service_scheduling"
	professionalAttempt := postgresGrant(customerPurpose, "professional-1", now, "v1", strings.Repeat("c", 64))
	if _, _, err = repository.Grant(ctx, professionalAttempt, "professional-customer-grant-1", strings.Repeat("8", 64)); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("professional membership must not grant customer consent purposes: %v", err)
	}
}
