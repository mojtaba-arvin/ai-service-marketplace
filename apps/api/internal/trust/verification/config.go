package verification

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketconfig"
)

var (
	ErrInvalidRuntimeConfig = errors.New("invalid trust verification runtime configuration")
	categoryIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._:-]{0,119}$`)
)

type RiskBinding struct {
	TenantRef string   `json:"tenant_ref"`
	MarketID string    `json:"market_id"`
	ServiceRisk string `json:"service_risk"`
	CategoryIDs []string `json:"category_ids"`
	AcademyAssessmentRequired bool `json:"academy_assessment_required,omitempty"`
}

type riskBinding struct {
	ServiceRisk string
	AcademyAssessmentRequired bool
}

type RequirementConfig struct {
	CheckID string `json:"check_id"`
	AdapterID string `json:"adapter_id"`
	Capability string `json:"capability"`
	ConsentMode ConsentMode `json:"consent_mode"`
	CategoryID string `json:"category_id,omitempty"`
	RecheckAfter string `json:"recheck_after"`
	ExpiresAfter string `json:"expires_after,omitempty"`
	RequiresReview bool `json:"requires_review,omitempty"`
}

type PolicyConfig struct {
	TenantRef string `json:"tenant_ref"`
	MarketID string `json:"market_id"`
	Locale string `json:"locale"`
	PolicyVersion string `json:"policy_version"`
	ServiceRisk string `json:"service_risk"`
	Requirements []RequirementConfig `json:"requirements"`
}

type AdapterConfig struct {
	MarketID string `json:"market_id"`
	Locale string `json:"locale"`
	PolicyVersion string `json:"policy_version"`
	Adapter string `json:"adapter"`
	Capabilities []string `json:"capabilities"`
}

type RuntimeConfig struct {
	RiskBindings []RiskBinding `json:"risk_bindings"`
	Policies []PolicyConfig `json:"policies"`
	Adapters []AdapterConfig `json:"adapters"`
}

type policyKey struct {
	tenant string
	market string
	locale string
	risk string
}

type resolvedPolicy struct {
	Policy Policy
	Available bool
	UnavailableReason string
}

// Runtime is an immutable deployment configuration snapshot. Risk bindings
// classify only explicitly named categories. A bound category without an exact
// current market/locale policy and provider capability is restricted but
// unavailable, so dispatch fails closed. No screening, consent, expiry, locale,
// or provider defaults are supplied here.
type Runtime struct {
	Service Service
	riskByCategory map[string]riskBinding
	policies map[policyKey]resolvedPolicy
}

func (r *Runtime) Resolve(tenantRef, marketID, locale, categoryID string) (Policy, bool, bool) {
	if r == nil {
		return Policy{}, false, true
	}
	binding, restricted := r.riskByCategory[riskBindingKey(tenantRef, marketID, categoryID)]
	if !restricted {
		return Policy{}, false, true
	}
	resolved, ok := r.policies[policyKey{tenant: tenantRef, market: marketID, locale: locale, risk: binding.ServiceRisk}]
	if !ok {
		return Policy{}, true, false
	}

	filtered := make([]Requirement, 0, len(resolved.Policy.Requirements))
	academyRequirementFound := false
	for _, requirement := range resolved.Policy.Requirements {
		if requirement.CategoryID == "" || requirement.CategoryID == categoryID {
			filtered = append(filtered, requirement)
		}
		if requirement.AdapterID == AcademyAssessmentAdapterID &&
			requirement.CategoryID == categoryID &&
			requirement.CheckID == AcademyCheckID(categoryID) {
			academyRequirementFound = true
		}
	}
	if len(filtered) == 0 || (binding.AcademyAssessmentRequired && !academyRequirementFound) {
		return Policy{}, true, false
	}
	policy := resolved.Policy
	policy.Requirements = filtered
	return policy, true, resolved.Available
}

func (r *Runtime) Requirement(tenantRef, marketID, locale, categoryID, checkID string) (Policy, Requirement, bool, bool) {
	policy, restricted, available := r.Resolve(tenantRef, marketID, locale, categoryID)
	if !restricted || !available {
		return policy, Requirement{}, restricted, available
	}
	for _, requirement := range policy.Requirements {
		if requirement.CheckID == checkID && (requirement.CategoryID == "" || requirement.CategoryID == categoryID) {
			return policy, requirement, true, true
		}
	}
	return policy, Requirement{}, true, false
}

func (r *Runtime) UnavailablePolicyCount() int {
	if r == nil {
		return 0
	}
	count := 0
	for _, policy := range r.policies {
		if !policy.Available {
			count++
		}
	}
	// A risk binding with no policy at all is still a restricted scope that
	// cannot be served. Count each tenant/market/risk scope once so startup
	// diagnostics do not imply that an empty policy list is healthy.
	missing := make(map[string]struct{})
	for bindingKey, binding := range r.riskByCategory {
		risk := binding.ServiceRisk
		parts := strings.Split(bindingKey, "\x00")
		if len(parts) != 3 {
			continue
		}
		scopeKey := parts[0] + "\x00" + parts[1] + "\x00" + risk
		hasPolicy := false
		for key := range r.policies {
			if key.tenant == parts[0] && key.market == parts[1] && key.risk == risk {
				hasPolicy = true
				break
			}
		}
		if !hasPolicy {
			missing[scopeKey] = struct{}{}
			continue
		}
		if binding.AcademyAssessmentRequired {
			hasAcademyRequirement := false
			for key, resolved := range r.policies {
				if key.tenant != parts[0] || key.market != parts[1] || key.risk != risk {
					continue
				}
				for _, requirement := range resolved.Policy.Requirements {
					if requirement.AdapterID == AcademyAssessmentAdapterID &&
						requirement.CategoryID == parts[2] &&
						requirement.CheckID == AcademyCheckID(parts[2]) {
						hasAcademyRequirement = true
						break
					}
				}
				if hasAcademyRequirement {
					break
				}
			}
			if !hasAcademyRequirement {
				missing[scopeKey] = struct{}{}
			}
		}
	}
	return count + len(missing)
}

func AcademyCheckID(categoryID string) string {
	if !categoryIDPattern.MatchString(categoryID) {
		return ""
	}
	sum := sha256.Sum256([]byte(categoryID))
	return "academy_" + hex.EncodeToString(sum[:24])
}

func riskBindingKey(tenantRef, marketID, categoryID string) string {
	return tenantRef + "\x00" + marketID + "\x00" + categoryID
}

// LoadRuntime reads adopter-owned policy JSON and validates each policy against
// the exact enabled market/locale row and explicit adapter capability matrix.
// Missing market, locale, policy, matrix, or compiled adapter implementation is
// represented as unavailable rather than silently falling back to another
// locale or provider. Malformed or ambiguous configuration is rejected.
func LoadRuntime(ctx context.Context, db marketconfig.Queryer, raw string, adapters map[string]Adapter) (*Runtime, error) {
	runtime := &Runtime{
		Service: Service{Adapters: adapters},
		riskByCategory: make(map[string]riskBinding),
		policies: make(map[policyKey]resolvedPolicy),
	}
	if strings.TrimSpace(raw) == "" {
		return runtime, nil
	}

	decoder := json.NewDecoder(bytes.NewBufferString(raw))
	decoder.DisallowUnknownFields()
	var config RuntimeConfig
	if err := decoder.Decode(&config); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidRuntimeConfig, err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("%w: trailing JSON value", ErrInvalidRuntimeConfig)
	}

	for _, binding := range config.RiskBindings {
		if !identifierPattern.MatchString(binding.TenantRef) ||
			!marketIDPattern.MatchString(binding.MarketID) ||
			!identifierPattern.MatchString(binding.ServiceRisk) ||
			len(binding.CategoryIDs) == 0 {
			return nil, ErrInvalidRuntimeConfig
		}
		for _, categoryID := range binding.CategoryIDs {
			if !categoryIDPattern.MatchString(categoryID) {
				return nil, ErrInvalidRuntimeConfig
			}
			key := riskBindingKey(binding.TenantRef, binding.MarketID, categoryID)
			if _, exists := runtime.riskByCategory[key]; exists {
				return nil, fmt.Errorf("%w: duplicate category risk binding", ErrInvalidRuntimeConfig)
			}
			runtime.riskByCategory[key] = riskBinding{ServiceRisk: binding.ServiceRisk, AcademyAssessmentRequired: binding.AcademyAssessmentRequired}
		}
	}

	policies := make([]Policy, 0, len(config.Policies))
	policyMarkets := make(map[policyKey]marketconfig.Config)
	policyKeys := make(map[policyKey]struct{})
	for _, item := range config.Policies {
		if !identifierPattern.MatchString(item.TenantRef) ||
			!marketIDPattern.MatchString(item.MarketID) ||
			!marketconfigLocalePattern.MatchString(item.Locale) ||
			item.PolicyVersion == "" || strings.TrimSpace(item.PolicyVersion) != item.PolicyVersion ||
			!identifierPattern.MatchString(item.ServiceRisk) ||
			len(item.Requirements) == 0 {
			return nil, ErrInvalidRuntimeConfig
		}
		key := policyKey{tenant: item.TenantRef, market: item.MarketID, locale: item.Locale, risk: item.ServiceRisk}
		if _, exists := policyKeys[key]; exists {
			return nil, fmt.Errorf("%w: duplicate tenant/market/locale/risk policy", ErrInvalidRuntimeConfig)
		}
		policyKeys[key] = struct{}{}

		requirements := make([]Requirement, 0, len(item.Requirements))
		for _, configured := range item.Requirements {
			interval, err := time.ParseDuration(strings.TrimSpace(configured.RecheckAfter))
			if err != nil || interval <= 0 {
				return nil, fmt.Errorf("%w: every recheck interval must be explicitly configured and positive", ErrInvalidRuntimeConfig)
			}
			var expiresAfter time.Duration
			if strings.TrimSpace(configured.ExpiresAfter) != "" {
				expiresAfter, err = time.ParseDuration(strings.TrimSpace(configured.ExpiresAfter))
				if err != nil || expiresAfter <= 0 {
					return nil, fmt.Errorf("%w: configured expiry must be explicitly positive", ErrInvalidRuntimeConfig)
				}
			}
			if configured.AdapterID == AcademyAssessmentAdapterID &&
				(!categoryIDPattern.MatchString(configured.CategoryID) ||
					configured.CheckID != AcademyCheckID(configured.CategoryID) ||
					configured.Capability != AcademyAssessmentCapability ||
					expiresAfter <= 0 || !configured.RequiresReview) {
				return nil, fmt.Errorf("%w: Academy checks require a category-scoped check ID, explicit expiry, and human review", ErrInvalidRuntimeConfig)
			}
			requirements = append(requirements, Requirement{
				CheckID: configured.CheckID,
				AdapterID: configured.AdapterID,
				Capability: configured.Capability,
				ConsentMode: configured.ConsentMode,
				CategoryID: configured.CategoryID,
				RecheckAfter: interval,
				ExpiresAfter: expiresAfter,
				RequiresReview: configured.RequiresReview,
			})
		}
		policy := Policy{
			TenantRef: item.TenantRef,
			MarketID: item.MarketID,
			Locale: item.Locale,
			PolicyVersion: item.PolicyVersion,
			ServiceRisk: item.ServiceRisk,
			Requirements: requirements,
		}
		policies = append(policies, policy)
	}

	for key := range policyKeys {
		matchedRisk := false
		for bindingKey, risk := range runtime.riskByCategory {
			if risk.ServiceRisk != key.risk {
				continue
			}
			parts := strings.Split(bindingKey, "\x00")
			if len(parts) == 3 && parts[0] == key.tenant && parts[1] == key.market {
				matchedRisk = true
				break
			}
		}
		if !matchedRisk {
			return nil, fmt.Errorf("%w: policy has no matching restricted category binding", ErrInvalidRuntimeConfig)
		}
	}

	availableMarketConfigs := make([]marketconfig.Config, 0, len(policies))
	for _, policy := range policies {
		if db == nil {
			continue
		}
		cfg, err := marketconfig.Load(ctx, db, policy.MarketID, policy.Locale)
		if err != nil {
			if errors.Is(err, marketconfig.ErrUnknownMarket) {
				continue
			}
			return nil, fmt.Errorf("load trust market configuration: %w", err)
		}
		availableMarketConfigs = append(availableMarketConfigs, cfg)
		policyMarkets[policyKey{tenant: policy.TenantRef, market: policy.MarketID, locale: policy.Locale, risk: policy.ServiceRisk}] = cfg
	}

	var registry *marketconfig.Registry
	if len(availableMarketConfigs) > 0 {
		unique := make(map[string]marketconfig.Config)
		for _, cfg := range availableMarketConfigs {
			unique[cfg.MarketID+"\x00"+cfg.Locale] = cfg
		}
		keys := make([]string, 0, len(unique))
		for key := range unique {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		configs := make([]marketconfig.Config, 0, len(unique))
		for _, key := range keys {
			configs = append(configs, unique[key])
		}
		var err error
		registry, err = marketconfig.New(configs)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidRuntimeConfig, err)
		}
	}

	var matrix *marketconfig.Matrix
	if registry != nil && len(config.Adapters) > 0 {
		var err error
		adapterConfigs := make([]marketconfig.AdapterConfig, 0, len(config.Adapters))
		for _, adapter := range config.Adapters {
			marketAvailable := false
			for key, market := range policyMarkets {
				if key.market == adapter.MarketID && key.locale == adapter.Locale && market.PolicyVersion == adapter.PolicyVersion {
					marketAvailable = true
					break
				}
			}
			if !marketAvailable {
				continue
			}
			adapterConfigs = append(adapterConfigs, marketconfig.AdapterConfig{
				MarketID: adapter.MarketID,
				Locale: adapter.Locale,
				PolicyVersion: adapter.PolicyVersion,
				Adapter: adapter.Adapter,
				Capabilities: append([]string(nil), adapter.Capabilities...),
			})
		}
		if len(adapterConfigs) > 0 {
			matrix, err = marketconfig.NewMatrix(registry, adapterConfigs)
			if err != nil {
				return nil, fmt.Errorf("%w: adapter capability matrix: %v", ErrInvalidRuntimeConfig, err)
			}
		}
	}
	runtime.Service = Service{Registry: registry, Matrix: matrix, Adapters: adapters}

	for _, policy := range policies {
		key := policyKey{tenant: policy.TenantRef, market: policy.MarketID, locale: policy.Locale, risk: policy.ServiceRisk}
		resolved := resolvedPolicy{Policy: policy}
		market, marketAvailable := policyMarkets[key]
		if !marketAvailable || market.PolicyVersion != policy.PolicyVersion {
			resolved.UnavailableReason = "exact enabled market policy version is unavailable"
		} else if registry == nil || matrix == nil {
			resolved.UnavailableReason = "market registry or explicit adapter capability matrix is unavailable"
		} else if err := policy.Validate(registry, matrix); err != nil {
			resolved.UnavailableReason = err.Error()
		} else {
			resolved.Available = true
			for _, requirement := range policy.Requirements {
				if adapters[requirement.AdapterID] == nil {
					resolved.Available = false
					resolved.UnavailableReason = "compiled provider adapter is unavailable"
					break
				}
			}
		}
		runtime.policies[key] = resolved
	}
	return runtime, nil
}

var (
	marketIDPattern = regexp.MustCompile(`^[A-Z]{2,8}$`)
	marketconfigLocalePattern = regexp.MustCompile(`^[a-z]{2,3}(-[A-Z]{2})?$`)
)
