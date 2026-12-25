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

func TestMarketPricePublicationIsAuthorizedImmutableAndIdempotentPostgres(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" { t.Skip("TEST_DATABASE_URL is not configured") }
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil { t.Fatal(err) }
	defer pool.Close()

	for _, name := range []string{"001_walking_skeleton.sql", "002_identity.sql", "004_catalog.sql", "005_pricing.sql"} {
		raw, readErr := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if readErr != nil { t.Fatal(readErr) }
		if _, err = execMigrationScript(ctx, pool, raw); err != nil { t.Fatalf("apply %s: %v", name, err) }
	}
	operator := Actor{SubjectID: "price-publisher-" + fmt.Sprint(time.Now().UnixNano()), TenantID: platformTenantID, Role: RoleOperator}
	if err = ensureTestOperatorGrants(ctx, pool, operator, ActionCatalogManage, ActionMarketConfigure); err != nil { t.Fatal(err) }
	store := &Store{DB: pool}

	marketCode := ""
	start := time.Now().UnixNano() % 676
	for offset := int64(0); offset < 676; offset++ {
		value := (start + offset) % 676
		candidate := string([]byte{byte('A' + value/26), byte('A' + value%26)})
		if candidate == "ZZ" { continue }
		var exists bool
		if err = pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM markets WHERE code=$1)", candidate).Scan(&exists); err != nil { t.Fatal(err) }
		if !exists { marketCode = candidate; break }
	}
	if marketCode == "" { t.Fatal("no unused market code available for price publication test") }
	if _, err = store.SaveMarket(ctx, operator, MarketConfig{
		Code: marketCode, DefaultLocale: "en", Currency: "USD", Timezone: "UTC",
		PolicyVersion: "price-publish-test", Enabled: true, Locales: []string{"en"}, TrafficClass: TrafficClassTest,
	}); err != nil { t.Fatal(err) }
	category, err := store.CreateCategory(ctx, nil, "price-publish-"+fmt.Sprint(time.Now().UnixNano()), "Price publication test")
	if err != nil { t.Fatal(err) }
	if _, err = pool.Exec(ctx, `
		INSERT INTO market_category_visibility(market_code,category_id,visible) VALUES($1,$2,true)
	`, marketCode, category.ID); err != nil { t.Fatal(err) }
	menu, err := store.CreatePriceMenu(ctx, category.ID, "price-publish-test")
	if err != nil { t.Fatal(err) }

	first, created, err := store.PublishMarketPriceVersion(ctx, operator, marketCode, menu.ID, "publish-1", nil, 4500, "USD")
	if err != nil || !created || first.VersionNo != 1 { t.Fatalf("first publication: version=%+v created=%v err=%v", first, created, err) }
	replayed, created, err := store.PublishMarketPriceVersion(ctx, operator, marketCode, menu.ID, "publish-1", nil, 4500, "USD")
	if err != nil || created || replayed.ID != first.ID { t.Fatalf("idempotent replay: version=%+v created=%v err=%v", replayed, created, err) }
	if _, _, err = store.PublishMarketPriceVersion(ctx, operator, marketCode, menu.ID, "publish-1", nil, 4600, "USD"); !errors.Is(err, ErrPricePublishIdempotencyConflict) {
		t.Fatalf("same key with changed amount must conflict: %v", err)
	}
	if _, _, err = store.PublishMarketPriceVersion(ctx, operator, marketCode, menu.ID, "publish-stale", nil, 4700, "USD"); !errors.Is(err, ErrPricePublishConflict) {
		t.Fatalf("stale expected active version must conflict: %v", err)
	}
	if _, _, err = store.PublishMarketPriceVersion(ctx, operator, marketCode, menu.ID, "publish-currency", &first.ID, 4700, "OMR"); !errors.Is(err, ErrPriceUnavailable) {
		t.Fatalf("market currency mismatch must fail closed: %v", err)
	}
	tenantOperator := Actor{SubjectID: "tenant-price-publisher-" + fmt.Sprint(time.Now().UnixNano()), TenantID: "tenant-not-platform", Role: RoleOperator}
	if err = ensureTestOperatorGrants(ctx, pool, tenantOperator, ActionCatalogManage); err != nil { t.Fatal(err) }
	if _, _, err = store.PublishMarketPriceVersion(ctx, tenantOperator, marketCode, menu.ID, "tenant-key", &first.ID, 4700, "USD"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-platform operator must not publish global catalog prices: %v", err)
	}

	second, created, err := store.PublishMarketPriceVersion(ctx, operator, marketCode, menu.ID, "publish-2", &first.ID, 5000, "USD")
	if err != nil || !created || second.VersionNo != 2 { t.Fatalf("second publication: version=%+v created=%v err=%v", second, created, err) }
	var activeID string
	if err = pool.QueryRow(ctx, "SELECT active_version_id FROM service_price_menus WHERE id=$1", menu.ID).Scan(&activeID); err != nil { t.Fatal(err) }
	if activeID != second.ID { t.Fatalf("active pointer=%s want=%s", activeID, second.ID) }
	if _, err = pool.Exec(ctx, "UPDATE service_price_versions SET amount_minor=1 WHERE id=$1", first.ID); err == nil {
		t.Fatal("published price versions must remain immutable")
	}

	// Two competing publishers using the same expected version must not both win.
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, key := range []string{"concurrent-a", "concurrent-b"} {
		wg.Add(1)
		go func(idempotencyKey string) {
			defer wg.Done()
			_, _, publishErr := store.PublishMarketPriceVersion(ctx, operator, marketCode, menu.ID, idempotencyKey, &second.ID, 5100, "USD")
			results <- publishErr
		}(key)
	}
	wg.Wait()
	close(results)
	successes, conflicts := 0, 0
	for publishErr := range results {
		if publishErr == nil { successes++; continue }
		if errors.Is(publishErr, ErrPricePublishConflict) { conflicts++; continue }
		t.Fatalf("unexpected concurrent publication error: %v", publishErr)
	}
	if successes != 1 || conflicts != 1 { t.Fatalf("expected one winner and one stale conflict; success=%d conflicts=%d", successes, conflicts) }
}
