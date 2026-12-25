package notifications

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func notificationPreferenceTestDB(t *testing.T) (*pgxpool.Pool, context.Context) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("notification_preferences_%d", time.Now().UnixNano())
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"001_walking_skeleton.sql", "002_identity.sql", "007_market_config.sql",
		"022_identity_memberships.sql", "052_identity_membership_lifecycle.sql",
		"079_notification_preferences.sql",
	} {
		raw, readErr := os.ReadFile(filepath.Join("..", "..", "..", "migrations", name))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if _, execErr := pool.Exec(ctx, string(raw), pgx.QueryExecModeSimpleProtocol); execErr != nil {
			t.Fatalf("apply %s: %v", name, execErr)
		}
	}
	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
	})
	return pool, ctx
}

func TestPostgresTransactionalPreferenceRequiresExplicitScopeAndAuditsChanges(t *testing.T) {
	db, ctx := notificationPreferenceTestDB(t)
	_, err := db.Exec(ctx, `
		INSERT INTO phone_identities(id,phone_e164) VALUES
			('customer-1','+4915112345678'),
			('customer-2','+4915112345679'),
			('professional-1','+4915112345680');
		INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled)
		VALUES('DE','de','EUR','Europe/Berlin','v1',true);
		INSERT INTO market_locales(market_code,locale,is_default) VALUES
			('DE','de',true), ('DE','en',false);
		INSERT INTO identity_memberships(id,identity_id,tenant_id,role)
		VALUES('membership-1','customer-1','tenant-1','customer'),
		      ('membership-2','customer-2','tenant-1','customer'),
		      ('membership-3','professional-1','tenant-1','professional');
	`)
	if err != nil {
		t.Fatal(err)
	}

	store := NewPostgresTransactionalPreferenceStore(db)
	if err = store.ValidateTransactionalScope(ctx, "DE", "de"); err != nil {
		t.Fatalf("configured market default locale should be accepted: %v", err)
	}
	if err = store.ValidateTransactionalScope(ctx, "DE", "en"); err != ErrPreferenceScopeInvalid {
		t.Fatalf("non-default supported locale must be rejected, got %v", err)
	}

	enabled, configured, err := store.CurrentTransactionalEnabled(ctx, "tenant-1", "customer-1", "DE", "de")
	if err != nil || configured || enabled {
		t.Fatalf("unset preference must not opt in: enabled=%t configured=%t err=%v", enabled, configured, err)
	}
	if err = store.SetTransactionalEnabled(ctx, "tenant-1", "customer-1", "customer", "DE", "de", true); err != nil {
		t.Fatal(err)
	}
	enabled, configured, err = store.CurrentTransactionalEnabled(ctx, "tenant-1", "customer-1", "DE", "de")
	if err != nil || !configured || !enabled {
		t.Fatalf("explicit customer opt-in not loaded: enabled=%t configured=%t err=%v", enabled, configured, err)
	}
	if err = store.SetTransactionalEnabled(ctx, "tenant-1", "customer-1", "customer", "DE", "de", true); err != nil {
		t.Fatal(err)
	}
	if err = store.SetTransactionalEnabled(ctx, "tenant-1", "customer-1", "customer", "DE", "de", false); err != nil {
		t.Fatal(err)
	}
	enabled, configured, err = store.CurrentTransactionalEnabled(ctx, "tenant-1", "customer-1", "DE", "de")
	if err != nil || !configured || enabled {
		t.Fatalf("explicit opt-out not loaded: enabled=%t configured=%t err=%v", enabled, configured, err)
	}

	if err = store.SetTransactionalEnabled(ctx, "tenant-1", "professional-1", "professional", "DE", "de", true); err != nil {
		t.Fatalf("professional preference should be supported: %v", err)
	}
	enabled, configured, err = store.CurrentTransactionalEnabled(ctx, "tenant-1", "professional-1", "DE", "de")
	if err != nil || !configured || !enabled {
		t.Fatalf("explicit professional opt-in not loaded: enabled=%t configured=%t err=%v", enabled, configured, err)
	}

	enabled, configured, err = store.CurrentTransactionalEnabled(ctx, "tenant-1", "customer-2", "DE", "de")
	if err != nil || configured || enabled {
		t.Fatalf("preference leaked across recipients: enabled=%t configured=%t err=%v", enabled, configured, err)
	}
	var customerEvents, professionalEvents int
	if err = db.QueryRow(ctx, `SELECT count(*) FROM notification_transactional_preference_events
		WHERE tenant_id='tenant-1' AND subject_identity_id='customer-1'`).Scan(&customerEvents); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow(ctx, `SELECT count(*) FROM notification_transactional_preference_events
		WHERE tenant_id='tenant-1' AND subject_identity_id='professional-1'`).Scan(&professionalEvents); err != nil {
		t.Fatal(err)
	}
	if customerEvents != 2 || professionalEvents != 1 {
		t.Fatalf("preference audit events customer=%d professional=%d, want 2 and 1", customerEvents, professionalEvents)
	}
	if _, err = db.Exec(ctx, `UPDATE notification_transactional_preference_events SET enabled=true`); err == nil {
		t.Fatal("preference audit events must be immutable")
	}
	if _, err = db.Exec(ctx, `DELETE FROM notification_transactional_preferences
		WHERE tenant_id='tenant-1' AND subject_identity_id='customer-1' AND market_id='DE' AND locale='de'`); err != nil {
		t.Fatalf("delete preference projection: %v", err)
	}
	if err = db.QueryRow(ctx, `SELECT count(*) FROM notification_transactional_preference_events
		WHERE tenant_id='tenant-1' AND subject_identity_id='customer-1'`).Scan(&customerEvents); err != nil {
		t.Fatal(err)
	}
	if customerEvents != 2 {
		t.Fatalf("deleting the current preference projection erased audit history: events=%d", customerEvents)
	}

	if _, err = db.Exec(ctx, `DELETE FROM phone_identities WHERE id='customer-1'`); err != nil {
		t.Fatalf("identity erasure must cascade preferences and audit events: %v", err)
	}
	var remaining int
	if err = db.QueryRow(ctx, `SELECT count(*) FROM notification_transactional_preferences WHERE subject_identity_id='customer-1'`).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("identity erasure left %d preference rows", remaining)
	}
	if err = db.QueryRow(ctx, `SELECT count(*) FROM notification_transactional_preference_events WHERE subject_identity_id='customer-1'`).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("identity erasure left %d preference audit rows", remaining)
	}
}
