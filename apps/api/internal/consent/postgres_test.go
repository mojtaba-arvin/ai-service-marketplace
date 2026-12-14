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
		"052_identity_membership_lifecycle.sql",
		"069_purpose_specific_consent.sql",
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

func postgresGrant(scope Scope, subjectID string, now time.Time, version, digest string) Consent {
	return Consent{
		TenantID: scope.TenantID, SubjectID: subjectID, MarketID: scope.MarketID,
		Locale: scope.Locale, Purpose: scope.Purpose, PolicyVersion: version,
		PolicyPublishedAt: now.Add(-time.Hour), DocumentSHA256: digest,
		GrantActorID: subjectID, GrantSource: GrantSourceCustomerExplicit, GrantedAt: now,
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
	if _, err = pool.Exec(ctx, "UPDATE consent_grants SET policy_version='tampered' WHERE id=$1", first.ID); err == nil {
		t.Fatal("consent grant provenance UPDATE was not rejected")
	}
	if _, err = pool.Exec(ctx, "DELETE FROM consent_grants WHERE id=$1", first.ID); err == nil {
		t.Fatal("consent grant DELETE was not rejected")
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
