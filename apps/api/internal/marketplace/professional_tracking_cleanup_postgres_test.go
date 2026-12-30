package marketplace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/consent"
)

func newProfessionalTrackingCleanupPostgresPool(t *testing.T) (*pgxpool.Pool, context.Context) {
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
	schema := fmt.Sprintf("professional_tracking_cleanup_%d", time.Now().UnixNano())
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		admin.Close()
		cancel()
		t.Fatalf("create isolated schema: %v", err)
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
		cancel()
		t.Fatalf("parse test database config: %v", err)
	}
	if config.ConnConfig.RuntimeParams == nil {
		config.ConnConfig.RuntimeParams = make(map[string]string)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema + ",public"
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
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
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cleanupCancel()
		_, _ = admin.Exec(cleanupCtx, "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
		cancel()
	})
	return pool, ctx
}

func seedProfessionalTrackingCleanupConsent(t *testing.T, pool *pgxpool.Pool, ctx context.Context) (string, string, string) {
	t.Helper()
	suffix := fmt.Sprint(time.Now().UnixNano())
	identityID := "tracking-professional-" + suffix
	tenantID := "tracking-tenant-" + suffix
	membershipID := "tracking-membership-" + suffix
	phone := fmt.Sprintf("+1555%010d", time.Now().UnixNano()%10_000_000_000)
	if _, err := pool.Exec(ctx, "INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)", identityID, phone); err != nil {
		t.Fatalf("insert professional identity: %v", err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO identity_memberships(id,identity_id,tenant_id,role) VALUES($1,$2,$3,'professional')",
		membershipID, identityID, tenantID); err != nil {
		t.Fatalf("insert professional membership: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	scope := consent.Scope{
		TenantID: tenantID,
		MarketID: "OM",
		Locale: "en-OM",
		Purpose: consent.PurposeProfessionalLocationTracking,
	}
	registry, err := consent.NewRegistry([]consent.Policy{{
		Scope: scope,
		Version: "tracking-policy-v1",
		DocumentSHA256: strings.Repeat("a", 64),
		Status: consent.PolicyPublished,
		Current: true,
		PublishedAt: now.Add(-time.Hour),
	}}, now)
	if err != nil {
		t.Fatalf("create consent policy registry: %v", err)
	}
	service := consent.Service{
		Policies: registry,
		Repository: consent.NewPostgresRepository(pool),
		Now: func() time.Time { return now },
	}
	grant, replayed, err := service.Grant(ctx, consent.Actor{TenantID: tenantID, IdentityID: identityID}, consent.GrantCommand{
		MarketID: "OM",
		Locale: "en-OM",
		Purpose: consent.PurposeProfessionalLocationTracking,
		PolicyVersion: "tracking-policy-v1",
		IdempotencyKey: "tracking-consent-grant-0001",
	})
	if err != nil || replayed || grant.ID == "" {
		t.Fatalf("grant professional tracking consent: grant=%#v replayed=%v err=%v", grant, replayed, err)
	}
	return identityID, tenantID, grant.ID
}

func insertProfessionalTrackingCleanupLocation(t *testing.T, pool *pgxpool.Pool, ctx context.Context, id, identityID, tenantID, consentID string, receivedAt, expiresAt time.Time) {
	t.Helper()
	_, err := pool.Exec(ctx, ` 
		INSERT INTO professional_location_updates
			(id,tenant_id,order_id,assignment_id,professional_identity_id,consent_id,market_code,
			 captured_at,received_at,expires_at,key_ref,nonce,ciphertext,content_fingerprint,idempotency_key_hash)
		VALUES($1,$2,$3,$4,$5,$6,'OM',$7,$8,$9,'kms://tracking/test',decode('01','hex'),
			decode('0203','hex'),$10,$11)
	`, id, tenantID, "order-"+id, "assignment-"+id, identityID, consentID,
		receivedAt.Add(-time.Second), receivedAt, expiresAt, strings.Repeat("a", 64), strings.Repeat("b", 64))
	if err != nil {
		t.Fatalf("insert location update %s: %v", id, err)
	}
}

func insertProfessionalTrackingCleanupArrival(t *testing.T, pool *pgxpool.Pool, ctx context.Context, id, identityID, tenantID, consentID string, observedAt, expiresAt time.Time) {
	t.Helper()
	var outboxID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO outbox_events(aggregate_type,aggregate_id,event_type,payload)
		VALUES('professional_arrival_bucket',$1,'professional.arrival_observed','{}'::jsonb)
		RETURNING id
	`, "bucket-"+id).Scan(&outboxID); err != nil {
		t.Fatalf("insert arrival outbox event %s: %v", id, err)
	}
	_, err := pool.Exec(ctx, `
		INSERT INTO professional_arrival_observations
			(id,tenant_id,order_id,assignment_id,professional_identity_id,consent_id,market_code,traffic_class,
			 category_code,region_key,scheduled_hour,market_timezone,source_version,consent_policy_version,
			 observed_at,duration_seconds,expires_at,idempotency_key_hash,request_fingerprint,outbox_event_id)
		VALUES($1,$2,$3,$4,$5,$6,'OM','test','home-cleaning','muscat/city/area',$7,'Asia/Muscat',
			'professional-tracking-v1','tracking-policy-v1',$8,1200,$9,$10,$11,$12)
	`, id, tenantID, "arrival-order-"+id, "arrival-assignment-"+id, identityID, consentID,
		observedAt.Truncate(time.Hour), observedAt, expiresAt, strings.Repeat("c", 64), strings.Repeat("d", 64), outboxID)
	if err != nil {
		t.Fatalf("insert arrival observation %s: %v", id, err)
	}
}

func TestCleanupExpiredProfessionalTrackingDeletesOnlyExpiredRowsWithinBatchLimit(t *testing.T) {
	pool, ctx := newProfessionalTrackingCleanupPostgresPool(t)
	identityID, tenantID, consentID := seedProfessionalTrackingCleanupConsent(t, pool, ctx)
	now := time.Now().UTC().Truncate(time.Microsecond)
	expiredReceivedAt := now.Add(-2 * time.Hour)
	expiredAt := now.Add(-time.Hour)
	activeReceivedAt := now.Add(-time.Minute)
	activeExpiresAt := now.Add(time.Hour)

	for _, id := range []string{"expired-location-1", "expired-location-2"} {
		insertProfessionalTrackingCleanupLocation(t, pool, ctx, id, identityID, tenantID, consentID, expiredReceivedAt, expiredAt)
	}
	insertProfessionalTrackingCleanupLocation(t, pool, ctx, "active-location", identityID, tenantID, consentID, activeReceivedAt, activeExpiresAt)

	for _, id := range []string{"expired-arrival-1", "expired-arrival-2"} {
		insertProfessionalTrackingCleanupArrival(t, pool, ctx, id, identityID, tenantID, consentID, expiredReceivedAt, expiredAt)
	}
	insertProfessionalTrackingCleanupArrival(t, pool, ctx, "active-arrival", identityID, tenantID, consentID, activeReceivedAt, activeExpiresAt)

	store := &Store{DB: pool}
	first, err := store.CleanupExpiredProfessionalTracking(ctx, 1)
	if err != nil {
		t.Fatalf("first bounded cleanup: %v", err)
	}
	if first.LocationUpdatesDeleted != 1 || first.ArrivalObservationsDeleted != 1 {
		t.Fatalf("first cleanup summary = %#v, want one row per table", first)
	}

	second, err := store.CleanupExpiredProfessionalTracking(ctx, 10)
	if err != nil {
		t.Fatalf("second cleanup: %v", err)
	}
	if second.LocationUpdatesDeleted != 1 || second.ArrivalObservationsDeleted != 1 {
		t.Fatalf("second cleanup summary = %#v, want remaining expired rows", second)
	}

	var expiredLocations, activeLocations, expiredArrivals, activeArrivals int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM professional_location_updates WHERE expires_at <= transaction_timestamp()").Scan(&expiredLocations); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM professional_location_updates WHERE id='active-location'").Scan(&activeLocations); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM professional_arrival_observations WHERE expires_at <= transaction_timestamp()").Scan(&expiredArrivals); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM professional_arrival_observations WHERE id='active-arrival'").Scan(&activeArrivals); err != nil {
		t.Fatal(err)
	}
	if expiredLocations != 0 || activeLocations != 1 || expiredArrivals != 0 || activeArrivals != 1 {
		t.Fatalf("retention result: expired locations=%d active locations=%d expired arrivals=%d active arrivals=%d",
			expiredLocations, activeLocations, expiredArrivals, activeArrivals)
	}

	if _, err = pool.Exec(ctx, "DELETE FROM professional_location_updates WHERE id='active-location'"); err == nil {
		t.Fatal("database allowed deletion of an unexpired location update")
	}
	if _, err = pool.Exec(ctx, "DELETE FROM professional_arrival_observations WHERE id='active-arrival'"); err == nil {
		t.Fatal("database allowed deletion of an unexpired arrival observation")
	}
	if _, err = store.CleanupExpiredProfessionalTracking(ctx, 0); err != ErrInvalidProfessionalTrackingCleanupLimit {
		t.Fatalf("zero cleanup limit error = %v, want ErrInvalidProfessionalTrackingCleanupLimit", err)
	}
	if _, err = store.CleanupExpiredProfessionalTracking(ctx, 501); err != ErrInvalidProfessionalTrackingCleanupLimit {
		t.Fatalf("oversized cleanup limit error = %v, want ErrInvalidProfessionalTrackingCleanupLimit", err)
	}
}
