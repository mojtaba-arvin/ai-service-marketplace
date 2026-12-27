package marketplace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func findOperatorFeatureFlagView(t *testing.T, views []OperatorFeatureFlagView, key string) OperatorFeatureFlagView {
	t.Helper()
	for _, view := range views {
		if view.Key == key {
			return view
		}
	}
	t.Fatalf("feature flag %q not found in %#v", key, views)
	return OperatorFeatureFlagView{}
}

func TestOperatorFeatureFlagPostgresLifecycleAuthorizationAndAudit(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	var schemaInstalled bool
	if err = pool.QueryRow(ctx, "SELECT to_regclass('operator_feature_flag_settings') IS NOT NULL").Scan(&schemaInstalled); err != nil {
		t.Fatal(err)
	}
	if !schemaInstalled {
		migration, readErr := os.ReadFile(filepath.Join("..", "..", "migrations", "086_operator_feature_flags.sql"))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if _, err = execMigrationScript(ctx, pool, migration); err != nil {
			t.Fatalf("apply operator feature flag migration: %v", err)
		}
	}

	operator := Actor{
		SubjectID: "operator-feature-flag-test-" + time.Now().UTC().Format("20060102150405.000000000"),
		TenantID: platformTenantID,
		Role: RoleOperator,
	}
	if err = ensureTestOperatorGrants(ctx, pool, operator, ActionMarketConfigure); err != nil {
		t.Fatal(err)
	}
	store := &Store{DB: pool}

	marketCode := unusedProviderMarketCode(t, ctx, pool)
	secondMarketCode := unusedProviderMarketCode(t, ctx, pool)
	for secondMarketCode == marketCode {
		secondMarketCode = unusedProviderMarketCode(t, ctx, pool)
	}
	for _, code := range []string{marketCode, secondMarketCode} {
		if _, err = store.SaveMarket(ctx, operator, MarketConfig{
			Code: strings.ToLower(code), DefaultLocale: "en", Currency: "OMR", Timezone: "Asia/Muscat",
			PolicyVersion: "feature-flag-test", Enabled: true, Locales: []string{"en"},
			TrafficClass: TrafficClassProduction,
		}); err != nil {
			t.Fatalf("create test market %s: %v", code, err)
		}
	}

	var categoryID string
	if err = pool.QueryRow(ctx, "SELECT id FROM service_categories WHERE enabled=true ORDER BY id LIMIT 1").Scan(&categoryID); err != nil {
		t.Fatalf("select enabled service category: %v", err)
	}

	if _, err = pool.Exec(ctx, `
		INSERT INTO market_category_visibility(market_code,category_id,visible)
		VALUES($1,$2,true)
		ON CONFLICT(market_code,category_id) DO UPDATE SET visible=true
	`, marketCode, categoryID); err != nil {
		t.Fatalf("make test category visible in market: %v", err)
	}

	tenantTarget := FeatureFlagTarget{TenantID: platformTenantID}
	marketTarget := FeatureFlagTarget{TenantID: platformTenantID, MarketCode: marketCode}
	categoryTarget := FeatureFlagTarget{TenantID: platformTenantID, MarketCode: marketCode, CategoryID: categoryID}

	tenantSetting, _, err := store.SetOperatorFeatureFlag(ctx, operator, FeatureFlagMutation{
		Key: "catalog.featured_content", Target: tenantTarget, Value: true, ExpectedVersion: 0, Reason: "enable platform default for controlled rollout",
	})
	if err != nil || tenantSetting.Version != 1 {
		t.Fatalf("create platform default: %#v %v", tenantSetting, err)
	}
	marketSetting, _, err := store.SetOperatorFeatureFlag(ctx, operator, FeatureFlagMutation{
		Key: "catalog.featured_content", Target: marketTarget, Value: false, ExpectedVersion: 0, Reason: "keep market rollout disabled",
	})
	if err != nil || marketSetting.Version != 1 {
		t.Fatalf("create market override: %#v %v", marketSetting, err)
	}
	categorySetting, _, err := store.SetOperatorFeatureFlag(ctx, operator, FeatureFlagMutation{
		Key: "catalog.featured_content", Target: categoryTarget, Value: true, ExpectedVersion: 0, Reason: "enable selected category",
	})
	if err != nil || categorySetting.Version != 1 {
		t.Fatalf("create category override: %#v %v", categorySetting, err)
	}

	views, err := store.ListOperatorFeatureFlags(ctx, operator, categoryTarget)
	if err != nil {
		t.Fatal(err)
	}
	categoryView := findOperatorFeatureFlagView(t, views, "catalog.featured_content")
	if !categoryView.Resolution.Effective || categoryView.Resolution.SourceScope != FeatureFlagSourceCategoryOverride ||
		categoryView.TargetValue == nil || !*categoryView.TargetValue || categoryView.TargetVersion != 1 {
		t.Fatalf("category override must win and expose its version: %#v", categoryView)
	}
	views, err = store.ListOperatorFeatureFlags(ctx, operator, marketTarget)
	if err != nil {
		t.Fatal(err)
	}
	marketView := findOperatorFeatureFlagView(t, views, "catalog.featured_content")
	if marketView.Resolution.Effective || marketView.Resolution.SourceScope != FeatureFlagSourceMarketOverride ||
		marketView.TargetValue == nil || *marketView.TargetValue || marketView.TargetVersion != 1 {
		t.Fatalf("market override must win over platform default: %#v", marketView)
	}
	views, err = store.ListOperatorFeatureFlags(ctx, operator, tenantTarget)
	if err != nil {
		t.Fatal(err)
	}
	tenantView := findOperatorFeatureFlagView(t, views, "catalog.featured_content")
	if !tenantView.Resolution.Effective || tenantView.Resolution.SourceScope != FeatureFlagSourceTenantDefault ||
		tenantView.TargetValue == nil || !*tenantView.TargetValue || tenantView.TargetVersion != 1 {
		t.Fatalf("platform default must win over the registry's disabled fallback: %#v", tenantView)
	}

	if _, _, err = store.SetOperatorFeatureFlag(ctx, operator, FeatureFlagMutation{
		Key: "catalog.featured_content", Target: marketTarget, Value: true, ExpectedVersion: 1, Reason: "update market rollout",
	}); err != nil {
		t.Fatalf("update market override: %v", err)
	}
	if _, _, err = store.SetOperatorFeatureFlag(ctx, operator, FeatureFlagMutation{
		Key: "catalog.featured_content", Target: marketTarget, Value: false, ExpectedVersion: 1, Reason: "stale write must fail",
	}); !errors.Is(err, ErrFeatureFlagVersionConflict) {
		t.Fatalf("stale market override must conflict: %v", err)
	}

	var successCount, conflictCount int
	var resultMu sync.Mutex
	var wg sync.WaitGroup
	for _, value := range []bool{false, true} {
		value := value
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, setErr := store.SetOperatorFeatureFlag(ctx, operator, FeatureFlagMutation{
				Key: "catalog.featured_content", Target: marketTarget, Value: value,
				ExpectedVersion: 2, Reason: "concurrent optimistic update",
			})
			resultMu.Lock()
			defer resultMu.Unlock()
			if setErr == nil {
				successCount++
			} else if errors.Is(setErr, ErrFeatureFlagVersionConflict) {
				conflictCount++
			} else {
				t.Errorf("unexpected concurrent feature flag update error: %v", setErr)
			}
		}()
	}
	wg.Wait()
	if successCount != 1 || conflictCount != 1 {
		t.Fatalf("concurrent stale-version writes: success=%d conflicts=%d; want 1/1", successCount, conflictCount)
	}

	otherMarketTarget := FeatureFlagTarget{TenantID: platformTenantID, MarketCode: secondMarketCode}
	if _, _, err = store.SetOperatorFeatureFlag(ctx, operator, FeatureFlagMutation{
		Key: "analytics.provider_supply", Target: marketTarget, Value: true, ExpectedVersion: 0, Reason: "enable one market only",
	}); err != nil {
		t.Fatalf("create isolated market flag: %v", err)
	}
	views, err = store.ListOperatorFeatureFlags(ctx, operator, otherMarketTarget)
	if err != nil {
		t.Fatal(err)
	}
	otherMarketView := findOperatorFeatureFlagView(t, views, "analytics.provider_supply")
	if otherMarketView.Resolution.Effective || otherMarketView.Resolution.SourceScope != FeatureFlagSourceRegistryDefault {
		t.Fatalf("market override must not leak to another market: %#v", otherMarketView)
	}

	if _, err = store.ListOperatorFeatureFlags(ctx, operator, FeatureFlagTarget{
		TenantID: platformTenantID, MarketCode: secondMarketCode, CategoryID: categoryID,
	}); !errors.Is(err, ErrFeatureFlagTargetUnavailable) {
		t.Fatalf("category without a visible market/category mapping must fail closed: %v", err)
	}
	if _, err = store.SaveMarket(ctx, operator, MarketConfig{
		Code: strings.ToLower(secondMarketCode), DefaultLocale: "en", Currency: "OMR", Timezone: "Asia/Muscat",
		PolicyVersion: "feature-flag-test-disabled", Enabled: false, Locales: []string{"en"},
		TrafficClass: TrafficClassProduction,
	}); err != nil {
		t.Fatalf("disable secondary test market: %v", err)
	}
	if _, err = store.ListOperatorFeatureFlags(ctx, operator, otherMarketTarget); !errors.Is(err, ErrFeatureFlagTargetUnavailable) {
		t.Fatalf("disabled market must dominate every feature flag override: %v", err)
	}

	if _, err = store.ListOperatorFeatureFlags(ctx, Actor{
		SubjectID: operator.SubjectID, TenantID: "tenant-other", Role: RoleOperator,
	}, FeatureFlagTarget{TenantID: "tenant-other", MarketCode: marketCode}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-platform tenant must not read platform feature flags: %v", err)
	}
	if _, _, err = store.SetOperatorFeatureFlag(ctx, Actor{
		SubjectID: operator.SubjectID, TenantID: "tenant-other", Role: RoleOperator,
	}, FeatureFlagMutation{
		Key: "catalog.featured_content", Target: FeatureFlagTarget{TenantID: "tenant-other", MarketCode: marketCode},
		Value: true, ExpectedVersion: 0, Reason: "unauthorized cross-tenant write",
	}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-platform tenant must not write platform feature flags: %v", err)
	}
	if _, err = store.ListOperatorFeatureFlags(ctx, operator, FeatureFlagTarget{
		TenantID: platformTenantID, MarketCode: marketCode, CategoryID: "missing-category",
	}); !errors.Is(err, ErrFeatureFlagTargetUnavailable) {
		t.Fatalf("unknown category target must fail closed: %v", err)
	}

	audit, err := store.ListOperatorFeatureFlagAudit(ctx, operator, "catalog.featured_content", categoryTarget)
	if err != nil {
		t.Fatal(err)
	}
	if len(audit) != 5 {
		t.Fatalf("applicable audit history has %d events; want 5: %#v", len(audit), audit)
	}
	foundCreate, foundUpdate := false, false
	for _, event := range audit {
		if event.ActorID != operator.SubjectID || event.TenantID != platformTenantID || strings.TrimSpace(event.Reason) == "" {
			t.Fatalf("audit event is missing actor, tenant or reason: %#v", event)
		}
		if event.PreviousVersion == 0 && event.BeforeValue == nil && event.NewVersion == 1 {
			foundCreate = true
		}
		if event.PreviousVersion == 1 && event.BeforeValue != nil && event.NewVersion == 2 {
			foundUpdate = true
		}
	}
	if !foundCreate || !foundUpdate {
		t.Fatalf("audit history must preserve before/after version transitions: %#v", audit)
	}

	if _, err = pool.Exec(ctx, "UPDATE operator_feature_flag_audit SET reason='tampered' WHERE tenant_id=$1 AND flag_key=$2", platformTenantID, "catalog.featured_content"); err == nil {
		t.Fatal("feature flag audit must reject UPDATE")
	}
	if _, err = pool.Exec(ctx, "DELETE FROM operator_feature_flag_audit WHERE tenant_id=$1 AND flag_key=$2", platformTenantID, "catalog.featured_content"); err == nil {
		t.Fatal("feature flag audit must reject DELETE")
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, "TRUNCATE operator_feature_flag_audit"); err == nil {
		_ = tx.Rollback(ctx)
		t.Fatal("feature flag audit must reject TRUNCATE")
	}
	_ = tx.Rollback(ctx)

	var settingID string
	if err = pool.QueryRow(ctx, "SELECT id FROM operator_feature_flag_settings WHERE tenant_id=$1 AND flag_key=$2 AND scope_key=$3", platformTenantID, "catalog.featured_content", "market:"+marketCode).Scan(&settingID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "UPDATE operator_feature_flag_settings SET last_reason='bypass' WHERE id=$1", settingID); err == nil {
		t.Fatal("feature flag settings must require a version increment")
	}
	if _, err = pool.Exec(ctx, "DELETE FROM operator_feature_flag_settings WHERE id=$1", settingID); err == nil {
		t.Fatal("feature flag settings must not be deleted")
	}
	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, "TRUNCATE operator_feature_flag_settings"); err == nil {
		_ = tx.Rollback(ctx)
		t.Fatal("feature flag settings must reject TRUNCATE")
	}
	_ = tx.Rollback(ctx)
}
