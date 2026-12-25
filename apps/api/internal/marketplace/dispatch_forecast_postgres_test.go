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

	for _, name := range []string{"001_walking_skeleton.sql", "002_identity.sql", "004_catalog.sql", "007_market_config.sql", "079_notification_preferences.sql"} {
		raw, readErr := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if _, err = execMigrationScript(ctx, pool, raw); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}

	operator := Actor{SubjectID: "forecast-operator-" + newTestID(t), TenantID: "forecast-tenant", Role: RoleOperator}
	if err = ensureTestOperatorGrants(ctx, pool, operator, ActionOrderAssign); err != nil {
		t.Fatal(err)
	}
	capacityMigration, readErr := os.ReadFile(filepath.Join("..", "..", "migrations", "080_dispatch_capacity_controls.sql"))
	if readErr != nil {
		t.Fatal(readErr)
	}
	if _, err = execMigrationScript(ctx, pool, capacityMigration); err != nil {
		t.Fatalf("apply 080_dispatch_capacity_controls.sql: %v", err)
	}
	grantID := "forecast-capacity-grant-" + newTestID(t)
	if _, err = pool.Exec(ctx, `
		INSERT INTO operator_action_grants
			(id,identity_id,tenant_id,action,granted_by_kind,grant_reason)
		VALUES($1,$2,$3,$4,'system_bootstrap','Dispatch forecast integration test')
	`, grantID, operator.SubjectID, operator.TenantID, string(ActionDispatchCapacityManage)); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `
		INSERT INTO operator_permission_events
			(grant_id,tenant_id,identity_id,action,event_type,actor_kind,reason,after_state)
		VALUES($1,$2,$3,$4,'granted','system_bootstrap','Dispatch forecast integration test','{"active":true}'::jsonb)
	`, grantID, operator.TenantID, operator.SubjectID, string(ActionDispatchCapacityManage)); err != nil {
		t.Fatal(err)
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
	if err = ensureTestOperatorGrants(ctx, pool, unauthorized, ActionOrderAssign); err != nil {
		t.Fatal(err)
	}
	if _, err = store.QueryDispatchSupplyForecast(ctx, unauthorized, input); !errors.Is(err, ErrForbidden) {
		t.Fatalf("operator without dispatch:capacity:manage must be rejected, got %v", err)
	}
	missingMarket := input
	missingMarket.MarketCode = "AE"
	if _, err = store.QueryDispatchSupplyForecast(ctx, operator, missingMarket); !errors.Is(err, ErrDispatchForecastMarketUnavailable) {
		t.Fatalf("unknown market must be unavailable, got %v", err)
	}
}
