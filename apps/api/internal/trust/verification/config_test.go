package verification

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketconfig"
)

type runtimeConfigRow struct {
	config marketconfig.Config
	err error
}

func (r runtimeConfigRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	if len(dest) != 5 {
		return errors.New("unexpected market config scan")
	}
	*dest[0].(*string) = r.config.MarketID
	*dest[1].(*string) = r.config.Locale
	*dest[2].(*string) = r.config.Currency
	*dest[3].(*string) = r.config.TimeZone
	*dest[4].(*string) = r.config.PolicyVersion
	return nil
}

type runtimeConfigQueryer struct {
	config marketconfig.Config
	err error
}

func (q runtimeConfigQueryer) QueryRow(context.Context, string, ...any) pgx.Row {
	return runtimeConfigRow{config: q.config, err: q.err}
}

type runtimeTestAdapter struct{}

func (runtimeTestAdapter) Check(context.Context, Request) (ProviderResult, error) {
	return ProviderResult{}, errors.New("not called by configuration tests")
}

func validRuntimeConfig() RuntimeConfig {
	return RuntimeConfig{
		RiskBindings: []RiskBinding{{
			TenantRef: "tenant-a",
			MarketID: "OM",
			ServiceRisk: "high",
			CategoryIDs: []string{"category-a"},
		}},
		Policies: []PolicyConfig{{
			TenantRef: "tenant-a",
			MarketID: "OM",
			Locale: "en-OM",
			PolicyVersion: "om-trust-v1",
			ServiceRisk: "high",
			Requirements: []RequirementConfig{{
				CheckID: "identity_check",
				AdapterID: "screening",
				Capability: "identity_check",
				ConsentMode: ConsentRequired,
				RecheckAfter: "720h",
			}},
		}},
		Adapters: []AdapterConfig{{
			MarketID: "OM",
			Locale: "en-OM",
			PolicyVersion: "om-trust-v1",
			Adapter: "screening",
			Capabilities: []string{"identity_check"},
		}},
	}
}

func runtimeJSON(t *testing.T, config RuntimeConfig) string {
	t.Helper()
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestLoadRuntimeResolvesExactConfiguredPolicyAndCapability(t *testing.T) {
	config := validRuntimeConfig()
	runtime, err := LoadRuntime(
		context.Background(),
		runtimeConfigQueryer{config: marketconfig.Config{
			MarketID: "OM", Locale: "en-OM", Currency: "OMR",
			TimeZone: "Asia/Muscat", PolicyVersion: "om-trust-v1",
		}},
		runtimeJSON(t, config),
		map[string]Adapter{"screening": runtimeTestAdapter{}},
	)
	if err != nil {
		t.Fatal(err)
	}
	policy, restricted, available := runtime.Resolve("tenant-a", "OM", "en-OM", "category-a")
	if !restricted || !available || policy.PolicyVersion != "om-trust-v1" {
		t.Fatalf("unexpected exact policy resolution: restricted=%v available=%v policy=%+v", restricted, available, policy)
	}
	_, requirement, restricted, available := runtime.Requirement("tenant-a", "OM", "en-OM", "category-a", "identity_check")
	if !restricted || !available || requirement.RecheckAfter.Hours() != 720 {
		t.Fatalf("unexpected requirement resolution: restricted=%v available=%v requirement=%+v", restricted, available, requirement)
	}
}

func TestLoadRuntimeDoesNotFallbackAcrossLocales(t *testing.T) {
	config := validRuntimeConfig()
	runtime, err := LoadRuntime(
		context.Background(),
		runtimeConfigQueryer{config: marketconfig.Config{
			MarketID: "OM", Locale: "en-OM", Currency: "OMR",
			TimeZone: "Asia/Muscat", PolicyVersion: "om-trust-v1",
		}},
		runtimeJSON(t, config),
		map[string]Adapter{"screening": runtimeTestAdapter{}},
	)
	if err != nil {
		t.Fatal(err)
	}
	_, restricted, available := runtime.Resolve("tenant-a", "OM", "ar-OM", "category-a")
	if !restricted || available {
		t.Fatalf("locale mismatch must be restricted/unavailable, got restricted=%v available=%v", restricted, available)
	}
}

func TestLoadRuntimeMissingPolicyOrAdapterFailsClosed(t *testing.T) {
	config := validRuntimeConfig()
	config.Policies = nil
	runtime, err := LoadRuntime(context.Background(), nil, runtimeJSON(t, config), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, restricted, available := runtime.Resolve("tenant-a", "OM", "en-OM", "category-a")
	if !restricted || available {
		t.Fatalf("missing policy must be restricted/unavailable, got restricted=%v available=%v", restricted, available)
	}
	if runtime.UnavailablePolicyCount() != 1 {
		t.Fatalf("missing policy must be reported in startup diagnostics, count=%d", runtime.UnavailablePolicyCount())
	}

	config = validRuntimeConfig()
	runtime, err = LoadRuntime(
		context.Background(),
		runtimeConfigQueryer{config: marketconfig.Config{
			MarketID: "OM", Locale: "en-OM", Currency: "OMR",
			TimeZone: "Asia/Muscat", PolicyVersion: "om-trust-v1",
		}},
		runtimeJSON(t, config),
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	_, restricted, available = runtime.Resolve("tenant-a", "OM", "en-OM", "category-a")
	if !restricted || available {
		t.Fatalf("missing compiled provider adapter must be restricted/unavailable, got restricted=%v available=%v", restricted, available)
	}
}

func TestLoadRuntimeDoesNotInventCategoryRiskOrPolicy(t *testing.T) {
	runtime, err := LoadRuntime(context.Background(), nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, restricted, available := runtime.Resolve("tenant-a", "OM", "en-OM", "category-a")
	if restricted || !available {
		t.Fatalf("unconfigured category must not receive invented screening policy, got restricted=%v available=%v", restricted, available)
	}
}

func TestLoadRuntimeRejectsAmbiguousAndDefaultlessConfiguration(t *testing.T) {
	config := validRuntimeConfig()
	config.RiskBindings = append(config.RiskBindings, config.RiskBindings[0])
	if _, err := LoadRuntime(context.Background(), nil, runtimeJSON(t, config), nil); !errors.Is(err, ErrInvalidRuntimeConfig) {
		t.Fatalf("duplicate risk binding should fail, got %v", err)
	}

	config = validRuntimeConfig()
	config.Policies[0].Requirements[0].RecheckAfter = ""
	if _, err := LoadRuntime(context.Background(), nil, runtimeJSON(t, config), nil); !errors.Is(err, ErrInvalidRuntimeConfig) {
		t.Fatalf("missing recheck policy must fail instead of inventing a default, got %v", err)
	}

	if _, err := LoadRuntime(context.Background(), nil, runtimeJSON(t, config)+" {}", nil); !errors.Is(err, ErrInvalidRuntimeConfig) {
		t.Fatalf("trailing JSON must fail, got %v", err)
	}
}

func TestLoadRuntimePolicyVersionMustMatchMarketConfiguration(t *testing.T) {
	config := validRuntimeConfig()
	runtime, err := LoadRuntime(
		context.Background(),
		runtimeConfigQueryer{config: marketconfig.Config{
			MarketID: "OM", Locale: "en-OM", Currency: "OMR",
			TimeZone: "Asia/Muscat", PolicyVersion: "om-trust-v2",
		}},
		runtimeJSON(t, config),
		map[string]Adapter{"screening": runtimeTestAdapter{}},
	)
	if err != nil {
		t.Fatal(err)
	}
	_, restricted, available := runtime.Resolve("tenant-a", "OM", "en-OM", "category-a")
	if !restricted || available {
		t.Fatalf("stale policy version must be restricted/unavailable, got restricted=%v available=%v", restricted, available)
	}
}
