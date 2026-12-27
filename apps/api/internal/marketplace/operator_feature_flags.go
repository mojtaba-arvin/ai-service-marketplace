package marketplace

import (
	"errors"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"
)

var (
	ErrFeatureFlagUnknownKey       = errors.New("unknown feature flag key")
	ErrFeatureFlagInvalidInput     = errors.New("invalid feature flag input")
	ErrFeatureFlagTargetUnavailable = errors.New("feature flag target is unavailable")
	ErrFeatureFlagUnsupportedTarget = errors.New("feature flag does not support this target")
	ErrFeatureFlagInvalidSnapshot  = errors.New("invalid feature flag read snapshot")
	ErrFeatureFlagVersionConflict  = errors.New("feature flag version conflict")
)

type FeatureFlagScope string

const (
	FeatureFlagScopeTenant   FeatureFlagScope = "tenant"
	FeatureFlagScopeMarket   FeatureFlagScope = "market"
	FeatureFlagScopeCategory FeatureFlagScope = "category"
)

type FeatureFlagSourceScope string

const (
	FeatureFlagSourceRegistryDefault FeatureFlagSourceScope = "registry_default"
	FeatureFlagSourceTenantDefault   FeatureFlagSourceScope = "tenant"
	FeatureFlagSourceMarketOverride  FeatureFlagSourceScope = "market"
	FeatureFlagSourceCategoryOverride FeatureFlagSourceScope = "category"
)

var (
	featureFlagKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9]*(?:[._-][a-z0-9]+)*$`)
	featureFlagIDPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,199}$`)
)

// FeatureFlagDefinition is code-owned metadata. Approval fields are required so
// a production key cannot be introduced without an owning capability decision.
// The closed production inventory is populated only from the maintainer-approved contract.
type FeatureFlagValueType string

const FeatureFlagValueBoolean FeatureFlagValueType = "boolean"

type FeatureFlagValidationRule string

const FeatureFlagValidationBoolean FeatureFlagValidationRule = "boolean"

type FeatureFlagDefinition struct {
	Key              string
	ValueType        FeatureFlagValueType
	ValidationRule   FeatureFlagValidationRule
	Owner            string
	Description      string
	SafeDefault      bool
	SupportsMarket   bool
	SupportsCategory bool
	ApprovedBy       string
	ApprovalRef      string
}

// FeatureFlagRegistry is immutable after construction. It is intentionally not
// populated from request data or database rows.
type FeatureFlagRegistry struct {
	definitions map[string]FeatureFlagDefinition
}

func NewFeatureFlagRegistry(definitions []FeatureFlagDefinition) (FeatureFlagRegistry, error) {
	registry := FeatureFlagRegistry{definitions: make(map[string]FeatureFlagDefinition, len(definitions))}
	for _, definition := range definitions {
		definition.Key = strings.ToLower(strings.TrimSpace(definition.Key))
		definition.Owner = strings.TrimSpace(definition.Owner)
		definition.Description = strings.TrimSpace(definition.Description)
		definition.ApprovedBy = strings.TrimSpace(definition.ApprovedBy)
		definition.ApprovalRef = strings.TrimSpace(definition.ApprovalRef)
		if !featureFlagKeyPattern.MatchString(definition.Key) || len(definition.Key) > 100 ||
			definition.ValueType != FeatureFlagValueBoolean || definition.ValidationRule != FeatureFlagValidationBoolean ||
			definition.Owner == "" || len(definition.Owner) > 100 ||
			definition.Description == "" || len(definition.Description) > 500 ||
			definition.ApprovedBy == "" || len(definition.ApprovedBy) > 200 ||
			definition.ApprovalRef == "" || len(definition.ApprovalRef) > 300 ||
			(definition.SupportsCategory && !definition.SupportsMarket) {
			return FeatureFlagRegistry{}, ErrFeatureFlagInvalidInput
		}
		if _, exists := registry.definitions[definition.Key]; exists {
			return FeatureFlagRegistry{}, ErrFeatureFlagInvalidInput
		}
		registry.definitions[definition.Key] = definition
	}
	return registry, nil
}

func (r FeatureFlagRegistry) Lookup(key string) (FeatureFlagDefinition, bool) {
	key = strings.ToLower(strings.TrimSpace(key))
	definition, ok := r.definitions[key]
	return definition, ok
}

func (r FeatureFlagRegistry) Keys() []string {
	keys := make([]string, 0, len(r.definitions))
	for key := range r.definitions {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// This closed inventory was selected by the maintainer in Issue #313's
// 2026-12-25 safe-flag contract. New keys require a separate capability decision;
// request payloads and database rows can never extend this registry.
var operatorFeatureFlagRegistry = func() FeatureFlagRegistry {
	registry, err := NewFeatureFlagRegistry([]FeatureFlagDefinition{
		{
			Key: "catalog.featured_content", ValueType: FeatureFlagValueBoolean, ValidationRule: FeatureFlagValidationBoolean,
			Owner: "catalog", Description: "Controls whether featured catalog content is exposed to customers.",
			SafeDefault: false, SupportsMarket: true, SupportsCategory: true,
			ApprovedBy: "maintainer", ApprovalRef: "Issue #313: maintainer-directed safe flag contract (2026-12-25)",
		},
		{
			Key: "dispatch.customer_choice", ValueType: FeatureFlagValueBoolean, ValidationRule: FeatureFlagValidationBoolean,
			Owner: "dispatch", Description: "Controls whether eligible customers may choose among dispatch offers.",
			SafeDefault: false, SupportsMarket: true, SupportsCategory: true,
			ApprovedBy: "maintainer", ApprovalRef: "Issue #313: maintainer-directed safe flag contract (2026-12-25)",
		},
		{
			Key: "growth.recurring_services", ValueType: FeatureFlagValueBoolean, ValidationRule: FeatureFlagValidationBoolean,
			Owner: "growth", Description: "Controls whether recurring service scheduling is available.",
			SafeDefault: false, SupportsMarket: true, SupportsCategory: true,
			ApprovedBy: "maintainer", ApprovalRef: "Issue #313: maintainer-directed safe flag contract (2026-12-25)",
		},
		{
			Key: "growth.referral_attribution", ValueType: FeatureFlagValueBoolean, ValidationRule: FeatureFlagValidationBoolean,
			Owner: "growth", Description: "Controls referral attribution and reward eligibility.",
			SafeDefault: false, SupportsMarket: true, SupportsCategory: true,
			ApprovedBy: "maintainer", ApprovalRef: "Issue #313: maintainer-directed safe flag contract (2026-12-25)",
		},
		{
			Key: "analytics.provider_supply", ValueType: FeatureFlagValueBoolean, ValidationRule: FeatureFlagValidationBoolean,
			Owner: "analytics", Description: "Controls provider-supply analytics read models and views.",
			SafeDefault: false, SupportsMarket: true, SupportsCategory: true,
			ApprovedBy: "maintainer", ApprovalRef: "Issue #313: maintainer-directed safe flag contract (2026-12-25)",
		},
	})
	if err != nil {
		panic(err)
	}
	return registry
}()

type FeatureFlagTarget struct {
	TenantID   string `json:"tenant_id"`
	MarketCode string `json:"market_code,omitempty"`
	CategoryID string `json:"category_id,omitempty"`
}

func (t FeatureFlagTarget) normalized() (FeatureFlagTarget, FeatureFlagScope, error) {
	t.TenantID = strings.TrimSpace(t.TenantID)
	t.MarketCode = strings.ToUpper(strings.TrimSpace(t.MarketCode))
	t.CategoryID = strings.TrimSpace(t.CategoryID)
	if !featureFlagIDPattern.MatchString(t.TenantID) {
		return FeatureFlagTarget{}, "", ErrFeatureFlagInvalidInput
	}
	if t.MarketCode != "" && !marketCodePattern.MatchString(t.MarketCode) {
		return FeatureFlagTarget{}, "", ErrFeatureFlagInvalidInput
	}
	if t.CategoryID != "" && (t.MarketCode == "" || !featureFlagIDPattern.MatchString(t.CategoryID)) {
		return FeatureFlagTarget{}, "", ErrFeatureFlagInvalidInput
	}
	switch {
	case t.CategoryID != "":
		return t, FeatureFlagScopeCategory, nil
	case t.MarketCode != "":
		return t, FeatureFlagScopeMarket, nil
	default:
		return t, FeatureFlagScopeTenant, nil
	}
}

type FeatureFlagSetting struct {
	Key     string            `json:"key"`
	Target  FeatureFlagTarget `json:"target"`
	Value   bool              `json:"value"`
	Version int64             `json:"version"`
}

// FeatureFlagReadSnapshot must be assembled from authoritative market/category
// rows and flag settings in one database read transaction. Version 1 deliberately
// uses direct reads and has no cache or cross-request stale-read window.
type FeatureFlagReadSnapshot struct {
	Target            FeatureFlagTarget
	MarketEnabled     bool
	CategoryAvailable bool
	Settings          []FeatureFlagSetting
}

type FeatureFlagResolution struct {
	Key           string                 `json:"key"`
	Target        FeatureFlagTarget       `json:"target"`
	Effective     bool                   `json:"effective"`
	SourceScope   FeatureFlagSourceScope  `json:"source_scope"`
	SourceTarget  FeatureFlagTarget       `json:"source_target"`
	SourceVersion int64                  `json:"source_version"`
	Inherited     bool                   `json:"inherited"`
}

func supportsFeatureFlagScope(definition FeatureFlagDefinition, scope FeatureFlagScope) bool {
	switch scope {
	case FeatureFlagScopeTenant:
		return true
	case FeatureFlagScopeMarket:
		return definition.SupportsMarket
	case FeatureFlagScopeCategory:
		return definition.SupportsCategory
	default:
		return false
	}
}

func settingSourceScope(scope FeatureFlagScope) FeatureFlagSourceScope {
	switch scope {
	case FeatureFlagScopeTenant:
		return FeatureFlagSourceTenantDefault
	case FeatureFlagScopeMarket:
		return FeatureFlagSourceMarketOverride
	case FeatureFlagScopeCategory:
		return FeatureFlagSourceCategoryOverride
	default:
		return FeatureFlagSourceRegistryDefault
	}
}

// ResolveFeatureFlag applies category > market > tenant-default precedence.
// It rejects snapshots containing foreign-tenant, foreign-market, duplicate or
// malformed rows rather than silently ignoring potentially unsafe data.
func ResolveFeatureFlag(registry FeatureFlagRegistry, key string, snapshot FeatureFlagReadSnapshot) (FeatureFlagResolution, error) {
	key = strings.ToLower(strings.TrimSpace(key))
	definition, ok := registry.Lookup(key)
	if !ok {
		return FeatureFlagResolution{}, ErrFeatureFlagUnknownKey
	}
	target, targetScope, err := snapshot.Target.normalized()
	if err != nil {
		return FeatureFlagResolution{}, err
	}
	if !supportsFeatureFlagScope(definition, targetScope) {
		return FeatureFlagResolution{}, ErrFeatureFlagUnsupportedTarget
	}
	if (targetScope == FeatureFlagScopeMarket || targetScope == FeatureFlagScopeCategory) && !snapshot.MarketEnabled {
		return FeatureFlagResolution{}, ErrFeatureFlagTargetUnavailable
	}
	if targetScope == FeatureFlagScopeCategory && !snapshot.CategoryAvailable {
		return FeatureFlagResolution{}, ErrFeatureFlagTargetUnavailable
	}

	settings := make(map[FeatureFlagScope]FeatureFlagSetting, 3)
	for _, setting := range snapshot.Settings {
		settingKey := strings.ToLower(strings.TrimSpace(setting.Key))
		settingTarget, settingScope, normalizeErr := setting.Target.normalized()
		if normalizeErr != nil || settingKey != key || settingTarget.TenantID != target.TenantID || setting.Version < 1 ||
			!supportsFeatureFlagScope(definition, settingScope) {
			return FeatureFlagResolution{}, ErrFeatureFlagInvalidSnapshot
		}
		if _, exists := settings[settingScope]; exists {
			return FeatureFlagResolution{}, ErrFeatureFlagInvalidSnapshot
		}
		switch settingScope {
		case FeatureFlagScopeTenant:
			// A tenant default is an ancestor of every target in that tenant.
		case FeatureFlagScopeMarket:
			if (targetScope != FeatureFlagScopeMarket && targetScope != FeatureFlagScopeCategory) || settingTarget.MarketCode != target.MarketCode {
				return FeatureFlagResolution{}, ErrFeatureFlagInvalidSnapshot
			}
		case FeatureFlagScopeCategory:
			if targetScope != FeatureFlagScopeCategory || settingTarget.MarketCode != target.MarketCode ||
				settingTarget.CategoryID != target.CategoryID {
				return FeatureFlagResolution{}, ErrFeatureFlagInvalidSnapshot
			}
		default:
			return FeatureFlagResolution{}, ErrFeatureFlagInvalidSnapshot
		}
		settings[settingScope] = setting
	}

	for _, scope := range []FeatureFlagScope{FeatureFlagScopeCategory, FeatureFlagScopeMarket, FeatureFlagScopeTenant} {
		setting, exists := settings[scope]
		if !exists {
			continue
		}
		sourceTarget, _, _ := setting.Target.normalized()
		return FeatureFlagResolution{
			Key: key, Target: target, Effective: setting.Value,
			SourceScope: settingSourceScope(scope), SourceTarget: sourceTarget,
			SourceVersion: setting.Version, Inherited: scope != targetScope,
		}, nil
	}

	return FeatureFlagResolution{
		Key: key, Target: target, Effective: definition.SafeDefault,
		SourceScope: FeatureFlagSourceRegistryDefault,
		SourceTarget: FeatureFlagTarget{TenantID: target.TenantID},
		Inherited: true,
	}, nil
}

type FeatureFlagMutation struct {
	ActorTenantID   string            // Derived from the authenticated server-side Actor.
	ActorID         string            // Derived from the authenticated server-side Actor.
	Key             string
	Target          FeatureFlagTarget
	Value           bool
	ExpectedVersion int64
	Reason          string
}

// ValidateFeatureFlagMutation validates domain input and optimistic concurrency.
// The caller must still check the dedicated persisted grant in the same database
// transaction as the write, and derive both actor fields from authenticated context.
func ValidateFeatureFlagMutation(registry FeatureFlagRegistry, currentVersion int64, mutation FeatureFlagMutation) (int64, error) {
	key := strings.ToLower(strings.TrimSpace(mutation.Key))
	definition, ok := registry.Lookup(key)
	if !ok {
		return 0, ErrFeatureFlagUnknownKey
	}
	target, scope, err := mutation.Target.normalized()
	if err != nil {
		return 0, err
	}
	if !supportsFeatureFlagScope(definition, scope) {
		return 0, ErrFeatureFlagUnsupportedTarget
	}
	if strings.TrimSpace(mutation.ActorID) == "" || strings.TrimSpace(mutation.ActorTenantID) != target.TenantID {
		return 0, ErrFeatureFlagInvalidInput
	}
	reason := strings.TrimSpace(mutation.Reason)
	if reason == "" || len(reason) > 500 || currentVersion < 0 || mutation.ExpectedVersion < 0 {
		return 0, ErrFeatureFlagInvalidInput
	}
	if currentVersion != mutation.ExpectedVersion {
		return 0, ErrFeatureFlagVersionConflict
	}
	if currentVersion == math.MaxInt64 {
		return 0, ErrFeatureFlagInvalidInput
	}
	return currentVersion + 1, nil
}

type FeatureFlagAuditEvent struct {
	TenantID        string            `json:"tenant_id"`
	ActorID         string            `json:"actor_id"`
	Key             string            `json:"key"`
	Target          FeatureFlagTarget `json:"target"`
	Reason          string            `json:"reason"`
	BeforeValue     *bool             `json:"before_value,omitempty"`
	AfterValue      bool              `json:"after_value"`
	PreviousVersion int64             `json:"previous_version"`
	NewVersion      int64             `json:"new_version"`
	CreatedAt       time.Time         `json:"created_at"`
}

// ValidateFeatureFlagAuditEvent validates an immutable event before insertion.
// Persistence must append this event in the same transaction as the versioned
// setting write; no application update/delete operation is provided.
func ValidateFeatureFlagAuditEvent(registry FeatureFlagRegistry, event FeatureFlagAuditEvent) error {
	key := strings.ToLower(strings.TrimSpace(event.Key))
	definition, ok := registry.Lookup(key)
	if !ok {
		return ErrFeatureFlagUnknownKey
	}
	target, scope, err := event.Target.normalized()
	if err != nil {
		return err
	}
	if event.TenantID != target.TenantID || strings.TrimSpace(event.ActorID) == "" ||
		strings.TrimSpace(event.Reason) == "" || len(strings.TrimSpace(event.Reason)) > 500 ||
		!supportsFeatureFlagScope(definition, scope) || event.PreviousVersion < 0 ||
		event.PreviousVersion == math.MaxInt64 || event.NewVersion != event.PreviousVersion+1 ||
		event.CreatedAt.IsZero() {
		return ErrFeatureFlagInvalidInput
	}
	if (event.PreviousVersion == 0 && event.BeforeValue != nil) ||
		(event.PreviousVersion > 0 && event.BeforeValue == nil) {
		return ErrFeatureFlagInvalidInput
	}
	return nil
}
