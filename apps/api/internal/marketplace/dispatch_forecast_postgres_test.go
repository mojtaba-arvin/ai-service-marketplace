package marketplace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestDispatchSupplyForecastAuthorizationAndGeographyFailClosedPostgres(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := "dispatch_forecast_test_" + fmt.Sprint(time.Now().UnixNano())
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") }()
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	for _, name := range []string{"001_walking_skeleton.sql", "002_identity.sql", "004_catalog.sql", "007_market_config.sql", "022_identity_memberships.sql", "031_operator_action_grants.sql", "032_operator_permission_event_integrity.sql", "052_identity_membership_lifecycle.sql", "076_provider_lifecycle_traffic_class.sql", "079_notification_preferences.sql", "080_dispatch_capacity_controls.sql"} {
		raw, readErr := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if _, err = execMigrationScript(ctx, pool, raw); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}

	operator := Actor{SubjectID: "forecast-operator-" + newTestID(t), TenantID: "forecast-tenant", Role: RoleOperator}
	phone := "+1" + fmt.Sprintf("%014d", time.Now().UnixNano()%100000000000000)
	if _, err = pool.Exec(ctx, `INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)`, operator.SubjectID, phone); err != nil {
		t.Fatalf("seed operator identity: %v", err)
	}
	membershipID := "forecast-membership-" + newTestID(t)
	if _, err = pool.Exec(ctx, `
		INSERT INTO identity_memberships(id,identity_id,tenant_id,role)
		VALUES($1,$2,$3,'operator')
	`, membershipID, operator.SubjectID, operator.TenantID); err != nil {
		t.Fatalf("seed operator membership: %v", err)
	}
	grantID := "forecast-capacity-grant-" + newTestID(t)
	if _, err = pool.Exec(ctx, `
		INSERT INTO operator_action_grants
			(id,identity_id,tenant_id,action,granted_by_kind,grant_reason)
		VALUES($1,$2,$3,$4,'system_bootstrap','Dispatch forecast integration test')
	`, grantID, operator.SubjectID, operator.TenantID, string(ActionDispatchCapacityManage)); err != nil {
		t.Fatalf("seed dispatch capacity grant: %v", err)
	}
	if _, err = pool.Exec(ctx, `
		INSERT INTO operator_permission_events
			(grant_id,tenant_id,identity_id,action,event_type,actor_kind,reason,after_state)
		VALUES($1,$2,$3,$4,'granted','system_bootstrap','Dispatch forecast integration test','{"active":true}'::jsonb)
	`, grantID, operator.TenantID, operator.SubjectID, string(ActionDispatchCapacityManage)); err != nil {
		t.Fatalf("seed dispatch capacity grant audit: %v", err)
	}

	analyticsGrantID := "forecast-analytics-grant-" + newTestID(t)
	if _, err = pool.Exec(ctx, `
		INSERT INTO operator_action_grants
			(id,identity_id,tenant_id,action,granted_by_kind,grant_reason)
		VALUES($1,$2,$3,$4,'system_bootstrap','AI forecast analytics read integration test')
	`, analyticsGrantID, operator.SubjectID, operator.TenantID, string(ActionAnalyticsRead)); err != nil {
		t.Fatalf("seed analytics read grant: %v", err)
	}
	if _, err = pool.Exec(ctx, `
		INSERT INTO operator_permission_events
			(grant_id,tenant_id,identity_id,action,event_type,actor_kind,reason,after_state)
		VALUES($1,$2,$3,$4,'granted','system_bootstrap','AI forecast analytics read integration test','{"active":true}'::jsonb)
	`, analyticsGrantID, operator.TenantID, operator.SubjectID, string(ActionAnalyticsRead)); err != nil {
		t.Fatalf("seed analytics read grant audit: %v", err)
	}
	if _, err = pool.Exec(ctx, `
		INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled)
		VALUES('OM','en','OMR','Asia/Muscat','forecast-test-v1',true)
	`); err != nil {
		t.Fatal(err)
	}

	emptyCatalogDir := t.TempDir()
	t.Setenv("GEOGRAPHY_CATALOG_DIR", emptyCatalogDir)
	store := &Store{DB: pool}
	input := DispatchForecastInput{
		MarketCode: "OM", RegionCode: "region-1", CityCode: "city-1", AreaCode: "area-1",
		AsOfDay: time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC), HorizonDays: 3,
	}
	result, err := store.QueryDispatchSupplyForecast(ctx, operator, input)
	if err != nil {
		t.Fatalf("authorized operator should receive a fail-closed forecast result: %v", err)
	}
	if result.Status != "unavailable" || result.RiskLevel != "unknown" || result.MarketTimezone != "Asia/Muscat" ||
		len(result.ReasonCodes) != 1 || result.ReasonCodes[0] != "geography_catalog_unavailable" ||
		result.DemandPerVerifiedActiveProvider != nil {
		t.Fatalf("missing authoritative geography must not produce a forecast: %#v", result)
	}
	if result.HorizonStart.Format(time.RFC3339) != "2026-12-25T20:00:00Z" ||
		result.HorizonEnd.Format(time.RFC3339) != "2026-12-28T20:00:00Z" ||
		result.ObservedFrom.Format(time.RFC3339) != "2026-11-25T20:00:00Z" ||
		result.ObservedTo.Format(time.RFC3339) != "2026-12-25T20:00:00Z" {
		t.Fatalf("forecast windows must use the persisted Asia/Muscat timezone: %#v", result)
	}

	unauthorized := Actor{SubjectID: "forecast-ungranted-" + newTestID(t), TenantID: operator.TenantID, Role: RoleOperator}
	unauthorizedPhone := "+1" + fmt.Sprintf("%014d", time.Now().UnixNano()%100000000000000)
	if _, err = pool.Exec(ctx, `INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)`, unauthorized.SubjectID, unauthorizedPhone); err != nil {
		t.Fatalf("seed unauthorized operator identity: %v", err)
	}
	unauthorizedMembershipID := "forecast-membership-" + newTestID(t)
	if _, err = pool.Exec(ctx, `
		INSERT INTO identity_memberships(id,identity_id,tenant_id,role)
		VALUES($1,$2,$3,'operator')
	`, unauthorizedMembershipID, unauthorized.SubjectID, unauthorized.TenantID); err != nil {
		t.Fatalf("seed unauthorized operator membership: %v", err)
	}
	unauthorizedGrantID := "forecast-order-grant-" + newTestID(t)
	if _, err = pool.Exec(ctx, `
		INSERT INTO operator_action_grants
			(id,identity_id,tenant_id,action,granted_by_kind,grant_reason)
		VALUES($1,$2,$3,$4,'system_bootstrap','Dispatch forecast negative authorization test')
	`, unauthorizedGrantID, unauthorized.SubjectID, unauthorized.TenantID, string(ActionOrderAssign)); err != nil {
		t.Fatalf("seed unrelated operator grant: %v", err)
	}
	if _, err = pool.Exec(ctx, `
		INSERT INTO operator_permission_events
			(grant_id,tenant_id,identity_id,action,event_type,actor_kind,reason,after_state)
		VALUES($1,$2,$3,$4,'granted','system_bootstrap','Dispatch forecast negative authorization test','{"active":true}'::jsonb)
	`, unauthorizedGrantID, unauthorized.TenantID, unauthorized.SubjectID, string(ActionOrderAssign)); err != nil {
		t.Fatalf("seed unrelated operator grant audit: %v", err)
	}
	if _, err = store.QueryDispatchSupplyForecast(ctx, unauthorized, input); !errors.Is(err, ErrForbidden) {
		t.Fatalf("operator without dispatch:capacity:manage must be rejected, got %v", err)
	}
	missingMarket := input
	missingMarket.MarketCode = "AE"
	if _, err = store.QueryDispatchSupplyForecast(ctx, operator, missingMarket); !errors.Is(err, ErrDispatchForecastMarketUnavailable) {
		t.Fatalf("unknown market must be unavailable, got %v", err)
	}

	aiForecast, err := store.QueryAIProductForecasts(ctx, operator, AIProductForecastInput{DispatchForecastInput: input})
	if err != nil {
		t.Fatalf("authorized operator should receive fail-closed AI forecast contracts: %v", err)
	}
	if len(aiForecast.Forecasts) != 3 || aiForecast.Forecasts[0].Status != "unavailable" ||
		!containsString(aiForecast.Forecasts[0].ReasonCodes, "geography_catalog_unavailable") ||
		aiForecast.Forecasts[1].Status != "unavailable" || aiForecast.Forecasts[2].Status != "unavailable" {
		t.Fatalf("missing authoritative geography and upstream ETA/price facts must remain unavailable: %#v", aiForecast)
	}
	if _, err = store.QueryAIProductForecasts(ctx, unauthorized, AIProductForecastInput{DispatchForecastInput: input}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("operator without analytics:read must not access AI forecasts, got %v", err)
	}
	crossTenantOperator := operator
	crossTenantOperator.TenantID = "tenant-not-authorized"
	if _, err = store.QueryAIProductForecasts(ctx, crossTenantOperator, AIProductForecastInput{DispatchForecastInput: input}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("operator from another tenant must not access forecast facts, got %v", err)
	}
	if _, err = store.QueryAIProductForecasts(ctx, operator, AIProductForecastInput{DispatchForecastInput: missingMarket}); !errors.Is(err, ErrDispatchForecastMarketUnavailable) {
		t.Fatalf("unknown market must not produce AI forecasts, got %v", err)
	}
}
