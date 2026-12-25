package marketplace

import (
	"context"
	"crypto/sha256"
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
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketconfig"
)

func changedInputForSavedAddress(input SavedAddressInput) SavedAddressInput {
	input.Label = "Office"
	return input
}

func TestSavedAddressCommandsPostgresReplayScopeAndConcurrency(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("saved_address_commands_%d", time.Now().UnixNano())
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
		t.Fatal(err)
	}
	if config.ConnConfig.RuntimeParams == nil { config.ConnConfig.RuntimeParams = map[string]string{} }
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		_, _ = admin.Exec(cleanupCtx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
	})

	execMigration := func(name string) {
		t.Helper()
		raw, readErr := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if _, execErr := pool.Exec(ctx, string(raw), pgx.QueryExecModeSimpleProtocol); execErr != nil {
			t.Fatalf("apply %s: %v", name, execErr)
		}
	}
	execMigration("002_identity.sql")
	execMigration("007_market_config.sql")
	if _, err = pool.Exec(ctx, `
		CREATE TABLE orders (
			id text PRIMARY KEY,
			customer_id text NOT NULL,
			tenant_id text NOT NULL,
			country_code char(2) NOT NULL
		)
	`); err != nil {
		t.Fatal(err)
	}
	execMigration("064_identity_address_book.sql")
	execMigration("077_identity_saved_address_commands.sql")

	for _, identity := range []struct{ id, phone string }{
		{"identity-1", "+19990000001"},
		{"identity-2", "+19990000002"},
	} {
		if _, err = pool.Exec(ctx, "INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)", identity.id, identity.phone); err != nil {
			t.Fatal(err)
		}
	}
	for _, market := range []struct{ code, locale, currency, timezone, policy string }{
		{"OM", "en-OM", "OMR", "Asia/Muscat", "test-v1"},
		{"OM", "ar-OM", "OMR", "Asia/Muscat", "test-v1"},
		{"US", "en-US", "USD", "America/New_York", "test-v1"},
	} {
		if _, err = pool.Exec(ctx, `
			INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled)
			VALUES($1,$2,$3,$4,$5,true)
			ON CONFLICT(code) DO NOTHING
		`, market.code, market.locale, market.currency, market.timezone, market.policy); err != nil {
			t.Fatal(err)
		}
		if _, err = pool.Exec(ctx, `
			INSERT INTO market_locales(market_code,locale,is_default)
			VALUES($1,$2,$3) ON CONFLICT DO NOTHING
		`, market.code, market.locale, market.locale == "en-OM" || market.locale == "en-US"); err != nil {
			t.Fatal(err)
		}
	}

	registry, err := marketconfig.New([]marketconfig.Config{
		{MarketID:"OM",Locale:"en-OM",Currency:"OMR",TimeZone:"Asia/Muscat",PolicyVersion:"test-v1"},
		{MarketID:"OM",Locale:"ar-OM",Currency:"OMR",TimeZone:"Asia/Muscat",PolicyVersion:"test-v1"},
		{MarketID:"US",Locale:"en-US",Currency:"USD",TimeZone:"America/New_York",PolicyVersion:"test-v1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	store := &Store{DB: pool}
	actor := Actor{SubjectID:"identity-1",TenantID:"tenant-1",Role:RoleCustomer}
	input := SavedAddressInput{Label:"Home",AddressLine1:"1 Example Street",Locality:"Muscat",CountryCode:"OM"}

	first, err := store.MutateSavedAddress(ctx, actor, registry, "OM", "en-OM", "create", "", "create-key", "", input, nil)
	if err != nil {
		t.Fatalf("first create: %v", err)
	}
	if first.Replayed || first.Address == nil || first.StatusCode != 201 {
		t.Fatalf("unexpected first create result: %#v", first)
	}
	replay, err := store.MutateSavedAddress(ctx, actor, registry, "OM", "en-OM", "create", "", "create-key", "", input, nil)
	if err != nil {
		t.Fatalf("create replay: %v", err)
	}
	if !replay.Replayed || replay.Address != nil || replay.Receipt.AddressID != first.Address.ID {
		t.Fatalf("replay did not return only the original opaque receipt: %#v", replay)
	}
	preflightReplay, found, lookupErr := store.LookupSavedAddressCommand(ctx, actor, registry, "OM", "en-OM", "create", "", "create-key", "", input)
	if lookupErr != nil || !found || !preflightReplay.Replayed || preflightReplay.Address != nil || preflightReplay.Receipt.AddressID != first.Address.ID {
		t.Fatalf("pre-geocoder replay lookup: result=%#v found=%v err=%v", preflightReplay, found, lookupErr)
	}
	if _, found, lookupErr = store.LookupSavedAddressCommand(ctx, actor, registry, "OM", "en-OM", "create", "", "create-key", "", changedInputForSavedAddress(input)); !errors.Is(lookupErr, ErrSavedAddressIdempotencyConflict) || found {
		t.Fatalf("pre-geocoder changed-payload lookup: found=%v err=%v", found, lookupErr)
	}
	createKeyHash := sha256.Sum256([]byte("create-key"))
	var receiptJSON string
	if err = pool.QueryRow(ctx, `
		SELECT row_to_json(saved_address_commands)::text FROM saved_address_commands
		WHERE tenant_id=$1 AND actor_identity_id=$2 AND market_code=$3 AND locale=$4
		  AND operation='create' AND idempotency_key_hash=$5
	`, actor.TenantID, actor.SubjectID, "OM", "en-OM", createKeyHash[:]).Scan(&receiptJSON); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(receiptJSON, "create-key") || strings.Contains(receiptJSON, "1 Example Street") || strings.Contains(receiptJSON, "Muscat") {
		t.Fatalf("command receipt persisted raw key or address data: %s", receiptJSON)
	}
	changed := input
	changed.Label = "Office"
	if _, err = store.MutateSavedAddress(ctx, actor, registry, "OM", "en-OM", "create", "", "create-key", "", changed, nil); !errors.Is(err, ErrSavedAddressIdempotencyConflict) {
		t.Fatalf("changed payload did not conflict: %v", err)
	}

	// The same key is isolated by actor, tenant, market, locale and operation.
	otherIdentity := Actor{SubjectID:"identity-2",TenantID:"tenant-1",Role:RoleCustomer}
	if _, err = store.MutateSavedAddress(ctx, otherIdentity, registry, "OM", "en-OM", "create", "", "create-key", "", input, nil); err != nil {
		t.Fatalf("cross-identity key scope: %v", err)
	}
	otherTenant := Actor{SubjectID:"identity-1",TenantID:"tenant-2",Role:RoleCustomer}
	if _, err = store.MutateSavedAddress(ctx, otherTenant, registry, "OM", "en-OM", "create", "", "create-key", "", input, nil); err != nil {
		t.Fatalf("cross-tenant key scope: %v", err)
	}
	usInput := input
	usInput.CountryCode = "US"
	if _, err = store.MutateSavedAddress(ctx, actor, registry, "US", "en-US", "create", "", "create-key", "", usInput, nil); err != nil {
		t.Fatalf("cross-market key scope: %v", err)
	}
	if _, err = store.MutateSavedAddress(ctx, actor, registry, "OM", "ar-OM", "create", "", "create-key", "", input, nil); err != nil {
		t.Fatalf("cross-locale key scope: %v", err)
	}

	updated := input
	updated.Label = "Updated Home"
	update, err := store.MutateSavedAddress(ctx, actor, registry, "OM", "en-OM", "update", first.Address.ID, "update-key", "", updated, nil)
	if err != nil || update.Address == nil || update.Address.Label != "Updated Home" || update.Replayed {
		t.Fatalf("update failed: result=%#v err=%v", update, err)
	}
	later := updated
	later.Label = "Changed Later"
	if result, laterErr := store.MutateSavedAddress(ctx, actor, registry, "OM", "en-OM", "update", first.Address.ID, "update-key-later", "", later, nil); laterErr != nil || result.Address == nil {
		t.Fatalf("later update failed: result=%#v err=%v", result, laterErr)
	}
	updateReplay, err := store.MutateSavedAddress(ctx, actor, registry, "OM", "en-OM", "update", first.Address.ID, "update-key", "", updated, nil)
	if err != nil || !updateReplay.Replayed || updateReplay.Address != nil || updateReplay.Receipt.AddressID != first.Address.ID {
		t.Fatalf("update replay failed: result=%#v err=%v", updateReplay, err)
	}
	var currentLabel string
	if err = pool.QueryRow(ctx, `SELECT label FROM customer_addresses WHERE id=$1`, first.Address.ID).Scan(&currentLabel); err != nil || currentLabel != "Changed Later" {
		t.Fatalf("update replay changed or exposed current address state: label=%q err=%v", currentLabel, err)
	}
	if _, err = store.MutateSavedAddress(ctx, actor, registry, "OM", "en-OM", "default", first.Address.ID, "default-key", "", SavedAddressInput{}, nil); err != nil {
		t.Fatalf("set default: %v", err)
	}
	defaultReplay, err := store.MutateSavedAddress(ctx, actor, registry, "OM", "en-OM", "default", first.Address.ID, "default-key", "", SavedAddressInput{}, nil)
	if err != nil || !defaultReplay.Replayed {
		t.Fatalf("default replay failed: result=%#v err=%v", defaultReplay, err)
	}
	if _, err = store.MutateSavedAddress(ctx, actor, registry, "OM", "en-OM", "delete", first.Address.ID, "delete-key", "", SavedAddressInput{}, nil); err != nil {
		t.Fatalf("delete: %v", err)
	}
	deleteReplay, err := store.MutateSavedAddress(ctx, actor, registry, "OM", "en-OM", "delete", first.Address.ID, "delete-key", "", SavedAddressInput{}, nil)
	if err != nil || !deleteReplay.Replayed || deleteReplay.Receipt.AddressID != first.Address.ID {
		t.Fatalf("delete replay failed: result=%#v err=%v", deleteReplay, err)
	}

	var created int
	var mu sync.Mutex
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i:=0;i<2;i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, callErr := store.MutateSavedAddress(ctx, actor, registry, "OM", "en-OM", "create", "", "concurrent-key", "", input, nil)
			if callErr != nil {
				errs <- callErr
				return
			}
			if !result.Replayed && result.Address != nil {
				mu.Lock()
				created++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	close(errs)
	for callErr := range errs {
		t.Fatal(callErr)
	}
	if created != 1 {
		t.Fatalf("concurrent identical command created %d records, want exactly one", created)
	}
	var commandCount int
	concurrentKeyHash := sha256.Sum256([]byte("concurrent-key"))
	if err = pool.QueryRow(ctx, `
		SELECT count(*) FROM saved_address_commands
		WHERE tenant_id='tenant-1' AND actor_identity_id='identity-1'
		  AND market_code='OM' AND locale='en-OM' AND operation='create'
		  AND idempotency_key_hash=$1
	`, concurrentKeyHash[:]).Scan(&commandCount); err != nil {
		t.Fatal(err)
	}
	if commandCount != 1 {
		t.Fatalf("concurrent command receipt count = %d, want 1", commandCount)
	}
}
	if _, err = pool.Exec(ctx, `DELETE FROM customer_addresses WHERE identity_id='identity-1'`); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `DELETE FROM phone_identities WHERE id='identity-1'`); err != nil {
		t.Fatal(err)
	}
	var remainingReceipts int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM saved_address_commands WHERE actor_identity_id='identity-1'`).Scan(&remainingReceipts); err != nil || remainingReceipts != 0 {
		t.Fatalf("identity erasure left %d command receipts; err=%v", remainingReceipts, err)
	}
}
