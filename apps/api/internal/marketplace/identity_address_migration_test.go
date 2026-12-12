package marketplace

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketconfig"
)

func TestPostgresIdentityAddressMigrationInvariants(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := fmt.Sprintf("identity_address_%d", time.Now().UnixNano())
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") }()

	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.MaxConns = 1
	if config.ConnConfig.RuntimeParams == nil {
		config.ConnConfig.RuntimeParams = map[string]string{}
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema + ",public"
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	migrations := []string{
		"001_walking_skeleton.sql",
		"002_identity.sql",
		"004_catalog.sql",
		"006_provider_eligibility.sql",
		"007_market_config.sql",
		"015_order_schedule.sql",
		"018_dispatch_offers.sql",
		"022_identity_memberships.sql",
		"023_order_tenant_scope.sql",
		"064_identity_address_book.sql",
	}
	for _, name := range migrations {
		script, readErr := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if _, err = execMigrationScript(ctx, pool, script); err != nil {
			t.Fatalf("migration %s: %v", name, err)
		}
	}
	// The production membership lifecycle migration adds this state column;
	// this focused migration test uses the minimal membership table foundation.
	if _, err = pool.Exec(ctx, `ALTER TABLE identity_memberships ADD COLUMN status text NOT NULL DEFAULT 'active'`); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled) VALUES('OM','en-US','OMR','Asia/Muscat','identity-test-v1',true)`,
		`INSERT INTO market_locales(market_code,locale,is_default) VALUES('OM','en-US',true),('OM','ar-OM',false)`,
		`INSERT INTO phone_identities(id,phone_e164) VALUES('identity-1','+96890000001'),('identity-2','+96890000002'),('professional-1','+96890000003'),('professional-2','+96890000004')`,
		`INSERT INTO identity_memberships(id,identity_id,tenant_id,role,status) VALUES
		 ('membership-customer-1','identity-1','tenant-1','customer','active'),
		 ('membership-customer-2','identity-2','tenant-2','customer','active'),
		 ('membership-professional-1','professional-1','tenant-1','professional','active'),
		 ('membership-professional-2','professional-2','tenant-1','professional','active')`,
		`INSERT INTO provider_profiles(id,identity_id,tenant_id,display_name) VALUES
		 ('provider-1','professional-1','tenant-1','Assigned professional'),
		 ('provider-2','professional-2','tenant-1','Unassigned professional')`,
		`INSERT INTO customer_addresses(id,identity_id,tenant_id,market_code,locale,label,address_line1,locality,country_code,formatted_address,is_default)
		 VALUES('address-1','identity-1','tenant-1','OM','en-US','Home','1 Example Street','Muscat','OM','1 Example Street, Muscat, OM',true)`,
	} {
		if _, err = pool.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}

	if _, err = pool.Exec(ctx, `INSERT INTO customer_addresses(id,identity_id,tenant_id,market_code,locale,label,address_line1,locality,country_code,formatted_address,is_default)
		VALUES('address-default-conflict','identity-1','tenant-1','OM','ar-OM','Home','2 Example Street','Muscat','OM','2 Example Street, Muscat, OM',true)`); err == nil {
		t.Fatal("a second default in another locale of the same market was accepted")
	}

	if _, err = pool.Exec(ctx, `INSERT INTO external_identity_links("provider",provider_subject,phone_identity_id)
		VALUES('google','provider-subject-1','identity-1')`); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO external_identity_links("provider",provider_subject,phone_identity_id)
		VALUES('google','provider-subject-1','identity-2')`); err == nil {
		t.Fatal("duplicate provider-subject link was accepted")
	}
	digest := sha256.Sum256([]byte("one-time-login-nonce"))
	if _, err = pool.Exec(ctx, `INSERT INTO external_identity_link_nonces(identity_id,"provider",nonce_hash,expires_at)
		VALUES(NULL,'google',$1,now()+interval '5 minutes')`, digest[:]); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO external_identity_link_nonces(identity_id,"provider",nonce_hash,expires_at)
		VALUES(NULL,'google',$1,now()+interval '5 minutes')`, digest[:]); err == nil {
		t.Fatal("duplicate provider-scoped nonce digest was accepted")
	}


	if _, err = pool.Exec(ctx, `INSERT INTO orders(id,customer_id,idempotency_key,amount_minor,currency,status,
		scheduled_at,country_code,region_code,city_code,area_code,tenant_id,assigned_provider_id,
		saved_address_id,order_address_snapshot,order_address_snapshot_at)
		SELECT 'order-1','identity-1','order-key-1',1000,'OMR','requested',now()+interval '1 day',
			'OM','muscat','muscat','area-1','tenant-1','provider-1',a.id,
			(SELECT jsonb_build_object('id',a.id,'label',a.label,'address_line1',a.address_line1,'address_line2',a.address_line2,
			 'locality',a.locality,'region',a.region,'postal_code',a.postal_code,'country_code',a.country_code,
			 'formatted_address',a.formatted_address,'latitude',a.latitude,'longitude',a.longitude)),
			now()
		FROM customer_addresses a WHERE a.id='address-1'`); err != nil {
		t.Fatalf("insert immutable address snapshot: %v", err)
	}
	store := &Store{DB: pool}
	registry, err := marketconfig.New([]marketconfig.Config{
		{MarketID: "OM", Locale: "en-US", Currency: "OMR", TimeZone: "Asia/Muscat", PolicyVersion: "identity-test-v1"},
		{MarketID: "OM", Locale: "ar-OM", Currency: "OMR", TimeZone: "Asia/Muscat", PolicyVersion: "identity-test-v1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	actor := Actor{SubjectID: "identity-1", TenantID: "tenant-1", Role: RoleCustomer}
	if _, err = store.CreateSavedAddress(ctx, actor, registry, "OM", "ar-OM", SavedAddressInput{
		Label: "Invalid country", AddressLine1: "2 Example Street", Locality: "Muscat", CountryCode: "AE",
	}, nil); !errors.Is(err, ErrInvalidAddress) {
		t.Fatalf("cross-market address was accepted: %v", err)
	}
	address, err := store.CreateSavedAddress(ctx, actor, registry, "OM", "ar-OM", SavedAddressInput{
		Label: "Work", AddressLine1: "2 Example Street", Locality: "Muscat", CountryCode: "OM",
	}, nil)
	if err != nil {
		t.Fatalf("create second-locale address: %v", err)
	}
	if err = store.SetDefaultSavedAddress(ctx, actor, registry, "OM", "ar-OM", address.ID); err != nil {
		t.Fatalf("set cross-locale market default: %v", err)
	}
	var defaultCount int
	var defaultID string
	if err = pool.QueryRow(ctx, `SELECT count(*),min(id) FROM customer_addresses WHERE identity_id='identity-1' AND tenant_id='tenant-1' AND market_code='OM' AND is_default=true`).Scan(&defaultCount, &defaultID); err != nil {
		t.Fatal(err)
	}
	if defaultCount != 1 || defaultID != address.ID {
		t.Fatalf("market default = %s (%d rows), want %s (1 row)", defaultID, defaultCount, address.ID)
	}
	customerSnapshot, err := store.GetOrderAddressSnapshot(ctx, Actor{SubjectID: "identity-1", TenantID: "tenant-1", Role: RoleCustomer}, "order-1")
	if err != nil || len(customerSnapshot) == 0 {
		t.Fatalf("owning customer could not retrieve order snapshot: %s %v", customerSnapshot, err)
	}
	if !strings.Contains(string(customerSnapshot), "1 Example Street") || strings.Contains(string(customerSnapshot), "2 Example Street") {
		t.Fatalf("order snapshot changed after the address-book default changed: %s", customerSnapshot)
	}
	professionalSnapshot, err := store.GetOrderAddressSnapshot(ctx, Actor{SubjectID: "professional-1", TenantID: "tenant-1", Role: RoleProfessional}, "order-1")
	if err != nil || len(professionalSnapshot) == 0 {
		t.Fatalf("currently assigned professional could not retrieve order snapshot: %s %v", professionalSnapshot, err)
	}
	if _, err = store.GetOrderAddressSnapshot(ctx, Actor{SubjectID: "professional-2", TenantID: "tenant-1", Role: RoleProfessional}, "order-1"); !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("unassigned professional received an order address: %v", err)
	}
	if _, err = store.GetOrderAddressSnapshot(ctx, Actor{SubjectID: "identity-2", TenantID: "tenant-2", Role: RoleCustomer}, "order-1"); !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("unrelated tenant received an order address: %v", err)
	}

	if _, err = pool.Exec(ctx, `UPDATE orders SET order_address_snapshot='{"address_line1":"tampered"}'::jsonb WHERE id='order-1'`); err == nil {
		t.Fatal("immutable order address snapshot was modified")
	}
	if _, err = pool.Exec(ctx, `UPDATE orders SET updated_at=now() WHERE id='order-1'`); err != nil {
		t.Fatalf("unrelated order metadata update was blocked: %v", err)
	}
	if err = store.DeleteSavedAddress(ctx, actor, registry, "OM", "en-US", "address-1"); !errors.Is(err, ErrAddressReferenced) {
		t.Fatalf("saved address referenced by an order was not protected: %v", err)
	}
}
