package marketplace

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func testFeatureFlagRegistry(t *testing.T, supportsCategory bool) FeatureFlagRegistry {
	t.Helper()
	registry, err := NewFeatureFlagRegistry([]FeatureFlagDefinition{{
		Key: "checkout.express",
		ValueType: FeatureFlagValueBoolean,
		ValidationRule: FeatureFlagValidationBoolean,
		Owner: "checkout",
		Description: "Controls availability of the express checkout entry point.",
		SafeDefault: false,
		SupportsMarket: true,
		SupportsCategory: supportsCategory,
		ApprovedBy: "test-capability-owner",
		ApprovalRef: "test-fixture-only",
	}})
	if err != nil {
		t.Fatalf("NewFeatureFlagRegistry: %v", err)
	}
	return registry
}

func featureFlagBool(value bool) *bool { return &value }

func TestNewFeatureFlagRegistryRequiresOwnerApprovalAndClosedKeys(t *testing.T) {
	_, err := NewFeatureFlagRegistry([]FeatureFlagDefinition{{
		Key: "checkout.express", ValueType: FeatureFlagValueBoolean, ValidationRule: FeatureFlagValidationBoolean, Owner: "checkout", Description: "Express checkout",
		SupportsMarket: true,
	}})
	if !errors.Is(err, ErrFeatureFlagInvalidInput) {
		t.Fatalf("expected approval metadata to be required, got %v", err)
	}

	_, err = NewFeatureFlagRegistry([]FeatureFlagDefinition{
		{Key: "checkout.express", ValueType: FeatureFlagValueBoolean, ValidationRule: FeatureFlagValidationBoolean, Owner: "checkout", Description: "Express checkout", SupportsMarket: true, ApprovedBy: "owner", ApprovalRef: "decision-1"},
		{Key: "checkout.express", ValueType: FeatureFlagValueBoolean, ValidationRule: FeatureFlagValidationBoolean, Owner: "checkout", Description: "Duplicate", SupportsMarket: true, ApprovedBy: "owner", ApprovalRef: "decision-2"},
	})
	if !errors.Is(err, ErrFeatureFlagInvalidInput) {
		t.Fatalf("expected duplicate key rejection, got %v", err)
	}
}

func TestFeatureFlagRegistryKeysAreSorted(t *testing.T) {
	registry, err := NewFeatureFlagRegistry([]FeatureFlagDefinition{
		{Key: "checkout.zeta", ValueType: FeatureFlagValueBoolean, ValidationRule: FeatureFlagValidationBoolean, Owner: "checkout", Description: "Zeta", ApprovedBy: "owner", ApprovalRef: "decision-z"},
		{Key: "checkout.alpha", ValueType: FeatureFlagValueBoolean, ValidationRule: FeatureFlagValidationBoolean, Owner: "checkout", Description: "Alpha", ApprovedBy: "owner", ApprovalRef: "decision-a"},
	})
	if err != nil {
		t.Fatal(err)
	}
	keys := registry.Keys()
	if len(keys) != 2 || keys[0] != "checkout.alpha" || keys[1] != "checkout.zeta" {
		t.Fatalf("unexpected registry key order: %#v", keys)
	}
}

func TestResolveFeatureFlagUsesCategoryMarketTenantPrecedence(t *testing.T) {
	registry := testFeatureFlagRegistry(t, true)
	target := FeatureFlagTarget{TenantID: "tenant-1", MarketCode: "om", CategoryID: "grocery"}
	resolution, err := ResolveFeatureFlag(registry, " CHECKOUT.EXPRESS ", FeatureFlagReadSnapshot{
		Target: target, MarketEnabled: true, CategoryAvailable: true,
		Settings: []FeatureFlagSetting{
			{Key: "checkout.express", Target: FeatureFlagTarget{TenantID: "tenant-1"}, Value: true, Version: 1},
			{Key: "checkout.express", Target: FeatureFlagTarget{TenantID: "tenant-1", MarketCode: "OM"}, Value: true, Version: 2},
			{Key: "checkout.express", Target: target, Value: false, Version: 3},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resolution.Effective || resolution.SourceScope != FeatureFlagSourceCategoryOverride ||
		resolution.SourceVersion != 3 || resolution.Inherited {
		t.Fatalf("category override did not win: %#v", resolution)
	}
}

func TestResolveFeatureFlagFallsBackToMarketTenantThenRegistryDefault(t *testing.T) {
	registry := testFeatureFlagRegistry(t, true)
	target := FeatureFlagTarget{TenantID: "tenant-1", MarketCode: "OM", CategoryID: "grocery"}

	tests := []struct {
		name       string
		settings   []FeatureFlagSetting
		wantValue  bool
		wantSource FeatureFlagSourceScope
		wantInherit bool
	}{
		{
			name: "market override",
			settings: []FeatureFlagSetting{
				{Key: "checkout.express", Target: FeatureFlagTarget{TenantID: "tenant-1"}, Value: false, Version: 1},
				{Key: "checkout.express", Target: FeatureFlagTarget{TenantID: "tenant-1", MarketCode: "OM"}, Value: true, Version: 2},
			},
			wantValue: true, wantSource: FeatureFlagSourceMarketOverride, wantInherit: true,
		},
		{
			name: "tenant default",
			settings: []FeatureFlagSetting{
				{Key: "checkout.express", Target: FeatureFlagTarget{TenantID: "tenant-1"}, Value: true, Version: 1},
			},
			wantValue: true, wantSource: FeatureFlagSourceTenantDefault, wantInherit: true,
		},
		{
			name: "registry safe default",
			settings: nil,
			wantValue: false, wantSource: FeatureFlagSourceRegistryDefault, wantInherit: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			resolution, err := ResolveFeatureFlag(registry, "checkout.express", FeatureFlagReadSnapshot{
				Target: target, MarketEnabled: true, CategoryAvailable: true, Settings: test.settings,
			})
			if err != nil {
				t.Fatal(err)
			}
			if resolution.Effective != test.wantValue || resolution.SourceScope != test.wantSource ||
				resolution.Inherited != test.wantInherit {
				t.Fatalf("unexpected resolution: %#v", resolution)
			}
		})
	}
}

func TestResolveFeatureFlagFailsClosedForUnavailableMarketAndCategory(t *testing.T) {
	registry := testFeatureFlagRegistry(t, true)
	marketTarget := FeatureFlagTarget{TenantID: "tenant-1", MarketCode: "OM"}
	_, err := ResolveFeatureFlag(registry, "checkout.express", FeatureFlagReadSnapshot{
		Target: marketTarget, MarketEnabled: false,
		Settings: []FeatureFlagSetting{{Key: "checkout.express", Target: marketTarget, Value: true, Version: 1}},
	})
	if !errors.Is(err, ErrFeatureFlagTargetUnavailable) {
		t.Fatalf("disabled market must dominate enabled flag, got %v", err)
	}

	categoryTarget := FeatureFlagTarget{TenantID: "tenant-1", MarketCode: "OM", CategoryID: "grocery"}
	_, err = ResolveFeatureFlag(registry, "checkout.express", FeatureFlagReadSnapshot{
		Target: categoryTarget, MarketEnabled: true, CategoryAvailable: false,
		Settings: []FeatureFlagSetting{{Key: "checkout.express", Target: categoryTarget, Value: true, Version: 1}},
	})
	if !errors.Is(err, ErrFeatureFlagTargetUnavailable) {
		t.Fatalf("unavailable category must dominate enabled flag, got %v", err)
	}
}

func TestResolveFeatureFlagRejectsForeignAndNonAncestorSettings(t *testing.T) {
	registry := testFeatureFlagRegistry(t, true)
	target := FeatureFlagTarget{TenantID: "tenant-1", MarketCode: "OM"}
	tests := []FeatureFlagSetting{
		{Key: "checkout.express", Target: FeatureFlagTarget{TenantID: "tenant-2"}, Value: true, Version: 1},
		{Key: "checkout.express", Target: FeatureFlagTarget{TenantID: "tenant-1", MarketCode: "US"}, Value: true, Version: 1},
	}
	for _, setting := range tests {
		_, err := ResolveFeatureFlag(registry, "checkout.express", FeatureFlagReadSnapshot{
			Target: target, MarketEnabled: true, Settings: []FeatureFlagSetting{setting},
		})
		if !errors.Is(err, ErrFeatureFlagInvalidSnapshot) {
			t.Fatalf("expected foreign setting to fail closed, got %v", err)
		}
	}
}

func TestResolveFeatureFlagRejectsUnknownKeyAndUnsupportedCategory(t *testing.T) {
	registry := testFeatureFlagRegistry(t, false)
	_, err := ResolveFeatureFlag(registry, "checkout.unknown", FeatureFlagReadSnapshot{
		Target: FeatureFlagTarget{TenantID: "tenant-1"},
	})
	if !errors.Is(err, ErrFeatureFlagUnknownKey) {
		t.Fatalf("expected unknown key rejection, got %v", err)
	}

	_, err = ResolveFeatureFlag(registry, "checkout.express", FeatureFlagReadSnapshot{
		Target: FeatureFlagTarget{TenantID: "tenant-1", MarketCode: "OM", CategoryID: "grocery"},
		MarketEnabled: true, CategoryAvailable: true,
	})
	if !errors.Is(err, ErrFeatureFlagUnsupportedTarget) {
		t.Fatalf("expected unsupported category rejection, got %v", err)
	}
}

func TestValidateFeatureFlagMutationUsesTenantActorAndExpectedVersion(t *testing.T) {
	registry := testFeatureFlagRegistry(t, true)
	mutation := FeatureFlagMutation{
		ActorTenantID: "tenant-1", ActorID: "operator-1", Key: "checkout.express",
		Target: FeatureFlagTarget{TenantID: "tenant-1", MarketCode: "OM"},
		Value: true, ExpectedVersion: 0, Reason: "Enable staged rollout",
	}
	next, err := ValidateFeatureFlagMutation(registry, 0, mutation)
	if err != nil || next != 1 {
		t.Fatalf("valid create should produce version 1, got version=%d err=%v", next, err)
	}

	mutation.ExpectedVersion = 0
	if _, err = ValidateFeatureFlagMutation(registry, 1, mutation); !errors.Is(err, ErrFeatureFlagVersionConflict) {
		t.Fatalf("stale expected version must conflict, got %v", err)
	}
	mutation.ExpectedVersion = 1
	mutation.ActorTenantID = "tenant-2"
	if _, err = ValidateFeatureFlagMutation(registry, 1, mutation); !errors.Is(err, ErrFeatureFlagInvalidInput) {
		t.Fatalf("cross-tenant actor must be rejected, got %v", err)
	}
	mutation.ActorTenantID = "tenant-1"
	mutation.Reason = " "
	if _, err = ValidateFeatureFlagMutation(registry, 1, mutation); !errors.Is(err, ErrFeatureFlagInvalidInput) {
		t.Fatalf("empty reason must be rejected, got %v", err)
	}
}

func TestValidateFeatureFlagAuditEventRequiresImmutableVersionChain(t *testing.T) {
	registry := testFeatureFlagRegistry(t, true)
	event := FeatureFlagAuditEvent{
		TenantID: "tenant-1", ActorID: "operator-1", Key: "checkout.express",
		Target: FeatureFlagTarget{TenantID: "tenant-1"}, Reason: "Enable staged rollout",
		AfterValue: true, PreviousVersion: 0, NewVersion: 1, CreatedAt: time.Now().UTC(),
	}
	if err := ValidateFeatureFlagAuditEvent(registry, event); err != nil {
		t.Fatalf("valid create audit event rejected: %v", err)
	}
	event.BeforeValue = featureFlagBool(false)
	if err := ValidateFeatureFlagAuditEvent(registry, event); !errors.Is(err, ErrFeatureFlagInvalidInput) {
		t.Fatalf("create event must not have a previous value, got %v", err)
	}
	event.PreviousVersion = 1
	event.NewVersion = 2
	if err := ValidateFeatureFlagAuditEvent(registry, event); err != nil {
		t.Fatalf("valid update audit event rejected: %v", err)
	}
	event.BeforeValue = nil
	if err := ValidateFeatureFlagAuditEvent(registry, event); !errors.Is(err, ErrFeatureFlagInvalidInput) {
		t.Fatalf("update event must include previous value, got %v", err)
	}
}

func TestFeatureFlagTargetRequiresMarketForCategory(t *testing.T) {
	_, _, err := (FeatureFlagTarget{TenantID: "tenant-1", CategoryID: "grocery"}).normalized()
	if !errors.Is(err, ErrFeatureFlagInvalidInput) {
		t.Fatalf("category without market must be rejected, got %v", err)
	}
}

func TestProductionFeatureFlagRegistryContainsOnlyMaintainerApprovedSafeKeys(t *testing.T) {
	want := []string{
		"analytics.provider_supply",
		"catalog.featured_content",
		"dispatch.customer_choice",
		"growth.recurring_services",
		"growth.referral_attribution",
	}
	keys := operatorFeatureFlagRegistry.Keys()
	if len(keys) != len(want) {
		t.Fatalf("production registry keys=%#v; want %#v", keys, want)
	}
	for i, key := range want {
		if keys[i] != key {
			t.Fatalf("production registry keys=%#v; want %#v", keys, want)
		}
		definition, ok := operatorFeatureFlagRegistry.Lookup(key)
		if !ok || definition.SafeDefault || !definition.SupportsMarket || !definition.SupportsCategory ||
			definition.ApprovedBy != "maintainer" || !strings.Contains(definition.ApprovalRef, "Issue #313") {
			t.Fatalf("production flag %q is not fail-closed and maintainer-approved: %#v", key, definition)
		}
	}
	if _, ok := operatorFeatureFlagRegistry.Lookup("catalog.unapproved_dynamic_key"); ok {
		t.Fatal("request or database data must not extend the code-owned flag registry")
	}
}

func TestResolveFeatureFlagRejectsDuplicateScopeRows(t *testing.T) {
	registry := testFeatureFlagRegistry(t, true)
	target := FeatureFlagTarget{TenantID: "tenant-1"}
	_, err := ResolveFeatureFlag(registry, "checkout.express", FeatureFlagReadSnapshot{
		Target: target,
		Settings: []FeatureFlagSetting{
			{Key: "checkout.express", Target: target, Value: false, Version: 1},
			{Key: "checkout.express", Target: target, Value: true, Version: 2},
		},
	})
	if !errors.Is(err, ErrFeatureFlagInvalidSnapshot) {
		t.Fatalf("duplicate scope rows must fail closed, got %v", err)
	}
}

func TestResolveTenantDefaultDoesNotRequireMarketState(t *testing.T) {
	registry := testFeatureFlagRegistry(t, true)
	target := FeatureFlagTarget{TenantID: "tenant-1"}
	resolution, err := ResolveFeatureFlag(registry, "checkout.express", FeatureFlagReadSnapshot{
		Target: target,
		Settings: []FeatureFlagSetting{
			{Key: "checkout.express", Target: target, Value: true, Version: 1},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !resolution.Effective || resolution.SourceScope != FeatureFlagSourceTenantDefault || resolution.Inherited {
		t.Fatalf("unexpected tenant-default resolution: %#v", resolution)
	}
}
