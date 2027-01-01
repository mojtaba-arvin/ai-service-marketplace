package marketplace

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

var (
	ErrMaintenanceContractInput = errors.New("invalid maintenance contract input")
	ErrMaintenanceContractForbidden = errors.New("maintenance contract operation forbidden")
	ErrMaintenanceContractNotFound = errors.New("maintenance contract not found")
	ErrMaintenanceContractConflict = errors.New("maintenance contract state or version conflict")
	ErrMaintenanceContractIdempotencyConflict = errors.New("maintenance contract idempotency key reused with different request")
	ErrMaintenanceContractSnapshotConflict = errors.New("maintenance contract version snapshot mismatch")
)

var (
	maintenanceContractCodePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,79}$`)
	maintenanceContractPolicyRefPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,119}$`)
	maintenanceContractVersionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,39}$`)
	maintenanceContractMarketCodePattern = regexp.MustCompile(`^[A-Z]{2}$`)
)

type MaintenanceContractServiceScope struct {
	MarketCode string `json:"market_code"`
	ServiceCode string `json:"service_code"`
	Description string `json:"description"`
}

type MaintenanceContractFrequency struct {
	Unit string `json:"unit"`
	IntervalCount int `json:"interval_count"`
	VisitsPerInterval int `json:"visits_per_interval"`
}

type MaintenanceContractLimit struct {
	Code string `json:"code"`
	Quantity int64 `json:"quantity"`
	Unit string `json:"unit"`
	PeriodUnit string `json:"period_unit"`
	PeriodCount int `json:"period_count"`
}

type MaintenanceContractApprovalRequirements struct {
	Required *bool `json:"required"`
	ApproverRoles []string `json:"approver_roles"`
}

type MaintenanceContractPriceBasis struct {
	Kind string `json:"kind"`
	Currency string `json:"currency,omitempty"`
	AmountMinor int64 `json:"amount_minor,omitempty"`
	PackageVersionID string `json:"package_version_id,omitempty"`
	PackageID string `json:"package_id,omitempty"`
	PriceMenuID string `json:"price_menu_id,omitempty"`
	PackageVersionNo int `json:"package_version_no,omitempty"`
	PriceVersionID string `json:"price_version_id,omitempty"`
	BillingIntervalUnit string `json:"billing_interval_unit,omitempty"`
	BillingIntervalCount int `json:"billing_interval_count,omitempty"`
}

type MaintenanceContractClause struct {
	PolicyReference string `json:"policy_reference"`
	Version string `json:"version"`
	Text string `json:"text"`
}

type MaintenanceContractTerms struct {
	EffectiveFrom time.Time `json:"effective_from"`
	EffectiveUntil *time.Time `json:"effective_until,omitempty"`
	ServiceScope []MaintenanceContractServiceScope `json:"service_scope"`
	Frequency MaintenanceContractFrequency `json:"frequency"`
	Entitlements []ServicePackageEntitlement `json:"entitlements"`
	Limits []MaintenanceContractLimit `json:"limits"`
	ApprovalRequirements MaintenanceContractApprovalRequirements `json:"approval_requirements"`
	PriceBasis MaintenanceContractPriceBasis `json:"price_basis"`
	CancellationTerms MaintenanceContractClause `json:"cancellation_terms"`
	RenewalTerms MaintenanceContractClause `json:"renewal_terms"`
}

type MaintenanceContractPropertySnapshot struct {
	ID string `json:"id"`
	Code string `json:"property_code"`
	Name string `json:"name"`
	CountryCode string `json:"country_code"`
	RegionCode string `json:"region_code"`
	CityCode string `json:"city_code"`
	AreaCode string `json:"area_code"`
}

type MaintenanceContractSummary struct {
	ID string `json:"id"`
	TenantID string `json:"tenant_id"`
	OrganizationID string `json:"organization_id"`
	ContractCode string `json:"contract_code"`
	State string `json:"state"`
	CurrentVersionID string `json:"current_version_id"`
	CurrentVersionNo int `json:"current_version_no"`
	EffectiveFrom time.Time `json:"effective_from"`
	EffectiveUntil *time.Time `json:"effective_until,omitempty"`
	PropertyCount int `json:"property_count"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type MaintenanceContractVersion struct {
	ID string `json:"id"`
	VersionNo int `json:"version_no"`
	Terms MaintenanceContractTerms `json:"terms"`
	Properties []MaintenanceContractPropertySnapshot `json:"properties"`
	ContentSHA256 string `json:"content_sha256"`
	CreatedByIdentityID string `json:"created_by_identity_id"`
	CreatedAt time.Time `json:"created_at"`
}

type MaintenanceContractDetail struct {
	Contract MaintenanceContractSummary `json:"contract"`
	CurrentVersion MaintenanceContractVersion `json:"current_version"`
}

type MaintenanceContractVersionSummary struct {
	ID string `json:"id"`
	VersionNo int `json:"version_no"`
	EffectiveFrom time.Time `json:"effective_from"`
	EffectiveUntil *time.Time `json:"effective_until,omitempty"`
	ContentSHA256 string `json:"content_sha256"`
	CreatedByIdentityID string `json:"created_by_identity_id"`
	CreatedAt time.Time `json:"created_at"`
}

type MaintenanceContractCommandResult struct {
	Contract MaintenanceContractDetail `json:"contract"`
	Replayed bool `json:"replayed"`
}

type CreateMaintenanceContractInput struct {
	ContractCode string `json:"contract_code"`
	PropertyIDs []string `json:"property_ids"`
	Terms MaintenanceContractTerms `json:"terms"`
}

type ReviseMaintenanceContractInput struct {
	ExpectedVersionID string `json:"expected_version_id"`
	PropertyIDs []string `json:"property_ids"`
	Terms MaintenanceContractTerms `json:"terms"`
}

type MaintenanceContractVersionCommandInput struct {
	ExpectedVersionID string `json:"expected_version_id"`
}

type MaintenanceContractReasonCommandInput struct {
	ExpectedVersionID string `json:"expected_version_id"`
	ReasonCode string `json:"reason_code"`
}

type maintenanceContractVersionHashInput struct {
	Terms MaintenanceContractTerms `json:"terms"`
	Properties []MaintenanceContractPropertySnapshot `json:"properties"`
}

func normalizeMaintenanceContractTerms(in MaintenanceContractTerms) (MaintenanceContractTerms, error) {
	in.EffectiveFrom = in.EffectiveFrom.UTC()
	if in.EffectiveFrom.IsZero() {
		return in, ErrMaintenanceContractInput
	}
	if in.EffectiveUntil != nil {
		value := in.EffectiveUntil.UTC()
		in.EffectiveUntil = &value
		if !value.After(in.EffectiveFrom) {
			return in, ErrMaintenanceContractInput
		}
	}
	if in.ServiceScope == nil || len(in.ServiceScope) == 0 || len(in.ServiceScope) > 50 {
		return in, ErrMaintenanceContractInput
	}
	seenScope := make(map[string]struct{}, len(in.ServiceScope))
	for i := range in.ServiceScope {
		item := &in.ServiceScope[i]
		item.MarketCode = strings.ToUpper(strings.TrimSpace(item.MarketCode))
		item.ServiceCode = strings.TrimSpace(item.ServiceCode)
		item.Description = strings.TrimSpace(item.Description)
		if !maintenanceContractMarketCodePattern.MatchString(item.MarketCode) ||
			!servicePackageCodePattern.MatchString(item.ServiceCode) ||
			len(item.Description) < 1 || len(item.Description) > 500 {
			return in, ErrMaintenanceContractInput
		}
		key := item.MarketCode + ":" + item.ServiceCode
		if _, ok := seenScope[key]; ok {
			return in, ErrMaintenanceContractInput
		}
		seenScope[key] = struct{}{}
	}
	sort.Slice(in.ServiceScope, func(i, j int) bool {
		if in.ServiceScope[i].MarketCode == in.ServiceScope[j].MarketCode {
			return in.ServiceScope[i].ServiceCode < in.ServiceScope[j].ServiceCode
		}
		return in.ServiceScope[i].MarketCode < in.ServiceScope[j].MarketCode
	})
	if validateServiceBillingInterval(in.Frequency.Unit, in.Frequency.IntervalCount) != nil ||
		in.Frequency.VisitsPerInterval < 1 || in.Frequency.VisitsPerInterval > 1000 {
		return in, ErrMaintenanceContractInput
	}
	if in.Entitlements == nil {
		return in, ErrMaintenanceContractInput
	}
	entitlements := append([]ServicePackageEntitlement(nil), in.Entitlements...)
	if _, err := validateServicePackageEntitlements(entitlements); err != nil {
		return in, ErrMaintenanceContractInput
	}
	in.Entitlements = entitlements
	if in.Limits == nil || len(in.Limits) > 50 {
		return in, ErrMaintenanceContractInput
	}
	seenLimits := make(map[string]struct{}, len(in.Limits))
	for i := range in.Limits {
		item := &in.Limits[i]
		item.Code = strings.TrimSpace(item.Code)
		item.Unit = strings.TrimSpace(item.Unit)
		item.PeriodUnit = strings.TrimSpace(item.PeriodUnit)
		if !servicePackageCodePattern.MatchString(item.Code) ||
			!servicePackageUnitPattern.MatchString(item.Unit) ||
			item.Quantity < 1 || item.Quantity > 1000000 ||
			validateServiceBillingInterval(item.PeriodUnit, item.PeriodCount) != nil {
			return in, ErrMaintenanceContractInput
		}
		if _, ok := seenLimits[item.Code]; ok {
			return in, ErrMaintenanceContractInput
		}
		seenLimits[item.Code] = struct{}{}
	}
	sort.Slice(in.Limits, func(i, j int) bool { return in.Limits[i].Code < in.Limits[j].Code })
	if in.ApprovalRequirements.Required == nil || in.ApprovalRequirements.ApproverRoles == nil {
		return in, ErrMaintenanceContractInput
	}
	roles := append([]string(nil), in.ApprovalRequirements.ApproverRoles...)
	seenRoles := make(map[string]struct{}, len(roles))
	for i := range roles {
		roles[i] = strings.TrimSpace(roles[i])
		if roles[i] != "owner" && roles[i] != "admin" {
			return in, ErrMaintenanceContractInput
		}
		if _, ok := seenRoles[roles[i]]; ok {
			return in, ErrMaintenanceContractInput
		}
		seenRoles[roles[i]] = struct{}{}
	}
	if *in.ApprovalRequirements.Required && len(roles) == 0 {
		return in, ErrMaintenanceContractInput
	}
	if !*in.ApprovalRequirements.Required && len(roles) != 0 {
		return in, ErrMaintenanceContractInput
	}
	sort.Strings(roles)
	in.ApprovalRequirements.ApproverRoles = roles

	in.PriceBasis.Kind = strings.TrimSpace(in.PriceBasis.Kind)
	in.PriceBasis.Currency = strings.ToUpper(strings.TrimSpace(in.PriceBasis.Currency))
	in.PriceBasis.PackageVersionID = strings.TrimSpace(in.PriceBasis.PackageVersionID)
	switch in.PriceBasis.Kind {
	case "fixed_amount":
		if ValidateAmount(in.PriceBasis.AmountMinor, in.PriceBasis.Currency) != nil ||
			in.PriceBasis.PackageVersionID != "" || in.PriceBasis.PackageID != "" || in.PriceBasis.PriceMenuID != "" ||
			in.PriceBasis.PackageVersionNo != 0 || in.PriceBasis.PriceVersionID != "" ||
			in.PriceBasis.BillingIntervalUnit != "" || in.PriceBasis.BillingIntervalCount != 0 {
			return in, ErrMaintenanceContractInput
		}
	case "service_package_version":
		if in.PriceBasis.PackageVersionID == "" || in.PriceBasis.AmountMinor != 0 ||
			in.PriceBasis.Currency != "" || in.PriceBasis.PackageID != "" || in.PriceBasis.PriceMenuID != "" ||
			in.PriceBasis.PackageVersionNo != 0 || in.PriceBasis.PriceVersionID != "" ||
			in.PriceBasis.BillingIntervalUnit != "" || in.PriceBasis.BillingIntervalCount != 0 {
			return in, ErrMaintenanceContractInput
		}
	default:
		return in, ErrMaintenanceContractInput
	}
	in.CancellationTerms.PolicyReference = strings.TrimSpace(in.CancellationTerms.PolicyReference)
	in.CancellationTerms.Version = strings.TrimSpace(in.CancellationTerms.Version)
	in.CancellationTerms.Text = strings.TrimSpace(in.CancellationTerms.Text)
	in.RenewalTerms.PolicyReference = strings.TrimSpace(in.RenewalTerms.PolicyReference)
	in.RenewalTerms.Version = strings.TrimSpace(in.RenewalTerms.Version)
	in.RenewalTerms.Text = strings.TrimSpace(in.RenewalTerms.Text)
	if !validMaintenanceContractClause(in.CancellationTerms) ||
		!validMaintenanceContractClause(in.RenewalTerms) {
		return in, ErrMaintenanceContractInput
	}
	return in, nil
}

func validMaintenanceContractClause(in MaintenanceContractClause) bool {
	in.PolicyReference = strings.TrimSpace(in.PolicyReference)
	in.Version = strings.TrimSpace(in.Version)
	in.Text = strings.TrimSpace(in.Text)
	return maintenanceContractPolicyRefPattern.MatchString(in.PolicyReference) &&
		maintenanceContractVersionPattern.MatchString(in.Version) &&
		len(in.Text) >= 1 && len(in.Text) <= 4000
}

func normalizeMaintenanceContractPropertyIDs(ids []string) ([]string, error) {
	if ids == nil || len(ids) == 0 || len(ids) > 100 {
		return nil, ErrMaintenanceContractInput
	}
	result := append([]string(nil), ids...)
	seen := make(map[string]struct{}, len(result))
	for i := range result {
		result[i] = strings.TrimSpace(result[i])
		if result[i] == "" || len(result[i]) > 200 {
			return nil, ErrMaintenanceContractInput
		}
		if _, ok := seen[result[i]]; ok {
			return nil, ErrMaintenanceContractInput
		}
		seen[result[i]] = struct{}{}
	}
	sort.Strings(result)
	return result, nil
}

func lockMaintenanceContractActorTx(ctx context.Context, tx pgx.Tx, actorID, tenantID, organizationID string, lock bool) (string, string, error) {
	query := `
		SELECT om.role,om.identity_role
		FROM organizations o
		JOIN organization_memberships om
		  ON om.organization_id=o.id AND om.tenant_id=o.tenant_id
		JOIN identity_memberships im
		  ON im.identity_id=om.identity_id AND im.tenant_id=om.tenant_id
		 AND im.role=om.identity_role AND im.status='active'
		WHERE o.id=$1 AND o.tenant_id=$2 AND o.status='active'
		  AND om.identity_id=$3 AND om.status='active'
	`
	if lock {
		query += " FOR UPDATE OF o,om,im"
	}
	var role, identityRole string
	err := tx.QueryRow(ctx, query, organizationID, tenantID, actorID).Scan(&role, &identityRole)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrMaintenanceContractNotFound
	}
	return role, identityRole, err
}

func requireMaintenanceContractManager(role string) error {
	if role != "owner" && role != "admin" && role != "manager" {
		return ErrMaintenanceContractForbidden
	}
	return nil
}

func requireMaintenanceContractWriter(role string) error {
	if role != "owner" && role != "admin" {
		return ErrMaintenanceContractForbidden
	}
	return nil
}

func lockMaintenanceContractCommandTx(ctx context.Context, tx pgx.Tx, tenantID, organizationID, actorID, commandType string, keyHash []byte) error {
	scope := tenantID + ":" + organizationID + ":" + actorID + ":" + commandType + ":" + hex.EncodeToString(keyHash)
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "maintenance-contract-command:"+scope)
	return err
}

func findMaintenanceContractCommandTx(ctx context.Context, tx pgx.Tx, tenantID, organizationID, actorID, commandType string, keyHash, requestHash []byte) (string, string, bool, error) {
	var storedHash []byte
	var contractID, versionID string
	err := tx.QueryRow(ctx, `
		SELECT request_hash,contract_id,version_id
		FROM maintenance_contract_commands
		WHERE tenant_id=$1 AND organization_id=$2 AND actor_identity_id=$3
		  AND command_type=$4 AND idempotency_key_hash=$5
		FOR SHARE
	`, tenantID, organizationID, actorID, commandType, keyHash).Scan(&storedHash, &contractID, &versionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	if !bytes.Equal(storedHash, requestHash) {
		return "", "", false, ErrMaintenanceContractIdempotencyConflict
	}
	return contractID, versionID, true, nil
}

func insertMaintenanceContractCommandTx(ctx context.Context, tx pgx.Tx, tenantID, organizationID, actorID, actorRole, commandType string, keyHash, requestHash []byte, contractID, versionID string) error {
	id, err := newID()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO maintenance_contract_commands(
			id,tenant_id,organization_id,actor_identity_id,actor_identity_role,command_type,
			idempotency_key_hash,request_hash,contract_id,version_id
		) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
	`, id, tenantID, organizationID, actorID, actorRole, commandType, keyHash, requestHash, contractID, versionID)
	return err
}

func appendMaintenanceContractAuditTx(ctx context.Context, tx pgx.Tx, contractID, versionID, tenantID, organizationID, actorID, actorRole, action, reasonCode string, details map[string]any) error {
	id, err := newID()
	if err != nil {
		return err
	}
	payload, err := json.Marshal(details)
	if err != nil {
		return err
	}
	var reason any
	if reasonCode != "" {
		reason = reasonCode
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO maintenance_contract_audit_events(
			id,contract_id,version_id,tenant_id,organization_id,actor_identity_id,actor_identity_role,
			action,reason_code,details
		) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::jsonb)
	`, id, contractID, versionID, tenantID, organizationID, actorID, actorRole, action, reason, payload)
	return err
}

func appendMaintenanceContractDomainEventTx(ctx context.Context, tx pgx.Tx, tenantID, contractID, eventType string, details map[string]any) error {
	id, err := newID()
	if err != nil {
		return err
	}
	payload, err := json.Marshal(details)
	if err != nil {
		return err
	}
	return appendDomainEvent(ctx, tx, outbox.DomainEvent{
		ID: id, Type: eventType, Version: 1, OccurredAt: time.Now().UTC(),
		TenantID: tenantID, Aggregate: outbox.EventAggregate{Type: "maintenance_contract", ID: contractID}, Data: payload,
	})
}

func resolveMaintenanceContractPriceBasisTx(ctx context.Context, tx pgx.Tx, terms MaintenanceContractTerms) (MaintenanceContractPriceBasis, error) {
	basis := terms.PriceBasis
	if basis.Kind == "fixed_amount" {
		return basis, nil
	}
	version, err := loadServicePackageVersionTx(ctx, tx, basis.PackageVersionID, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return MaintenanceContractPriceBasis{}, ErrServicePackageVersionNotFound
	}
	if err != nil {
		return MaintenanceContractPriceBasis{}, err
	}
	if version.Status != "published" {
		return MaintenanceContractPriceBasis{}, ErrServicePackageVersionConflict
	}
	matched := false
	for _, item := range terms.ServiceScope {
		if item.MarketCode == version.MarketCode && item.ServiceCode == version.ServiceCode {
			matched = true
			break
		}
	}
	if !matched || terms.Frequency.Unit != version.BillingIntervalUnit || terms.Frequency.IntervalCount != version.BillingIntervalCount {
		return MaintenanceContractPriceBasis{}, ErrMaintenanceContractInput
	}
	contractEntitlementsHash, err := serviceHash(terms.Entitlements)
	if err != nil { return MaintenanceContractPriceBasis{}, err }
	packageEntitlementsHash, err := serviceHash(version.Entitlements)
	if err != nil { return MaintenanceContractPriceBasis{}, err }
	if !bytes.Equal(contractEntitlementsHash, packageEntitlementsHash) {
		return MaintenanceContractPriceBasis{}, ErrMaintenanceContractInput
	}
	return MaintenanceContractPriceBasis{
		Kind: "service_package_version",
		Currency: version.Currency,
		AmountMinor: version.AmountMinor,
		PackageVersionID: version.ID,
		PackageID: version.PackageID,
		PriceMenuID: version.PriceMenuID,
		PackageVersionNo: version.VersionNo,
		PriceVersionID: version.PriceVersionID,
		BillingIntervalUnit: version.BillingIntervalUnit,
		BillingIntervalCount: version.BillingIntervalCount,
	}, nil
}

func validateMaintenanceContractScopeTx(ctx context.Context, tx pgx.Tx, scope []MaintenanceContractServiceScope) error {
	for _, item := range scope {
		var exists bool
		err := tx.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1
				FROM markets mk
				JOIN market_category_visibility v
				  ON v.market_code=mk.code AND v.visible=true
				JOIN service_price_menus m ON m.category_id=v.category_id
				WHERE mk.code=$1 AND mk.enabled=true AND m.service_code=$2
			)
		`, item.MarketCode, item.ServiceCode).Scan(&exists)
		if err != nil {
			return err
		}
		if !exists {
			return ErrMaintenanceContractInput
		}
	}
	return nil
}

func loadActiveMaintenanceContractPropertiesTx(ctx context.Context, tx pgx.Tx, tenantID, organizationID string, propertyIDs []string, scope []MaintenanceContractServiceScope) ([]MaintenanceContractPropertySnapshot, error) {
	rows, err := tx.Query(ctx, `
		SELECT p.id,p.property_code,p.name,p.country_code,p.region_code,p.city_code,p.area_code
		FROM properties p
		JOIN organizations o ON o.id=p.organization_id AND o.tenant_id=p.tenant_id
		WHERE p.tenant_id=$1 AND p.organization_id=$2 AND p.status='active' AND o.status='active'
		  AND p.id=ANY($3::text[])
		ORDER BY p.property_code,p.id
		FOR SHARE OF p,o
	`, tenantID, organizationID, propertyIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]MaintenanceContractPropertySnapshot, 0, len(propertyIDs))
	for rows.Next() {
		var item MaintenanceContractPropertySnapshot
		if err = rows.Scan(&item.ID, &item.Code, &item.Name, &item.CountryCode, &item.RegionCode, &item.CityCode, &item.AreaCode); err != nil {
			return nil, err
		}
		marketCovered := false
		for _, scopeItem := range scope {
			if scopeItem.MarketCode == item.CountryCode {
				marketCovered = true
				break
			}
		}
		if !marketCovered {
			return nil, ErrMaintenanceContractInput
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(items) != len(propertyIDs) {
		return nil, ErrMaintenanceContractNotFound
	}
	return items, nil
}

func maintenanceContractVersionHash(terms MaintenanceContractTerms, properties []MaintenanceContractPropertySnapshot) ([]byte, error) {
	sorted := append([]MaintenanceContractPropertySnapshot(nil), properties...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Code == sorted[j].Code {
			return sorted[i].ID < sorted[j].ID
		}
		return sorted[i].Code < sorted[j].Code
	})
	return serviceHash(maintenanceContractVersionHashInput{Terms: terms, Properties: sorted})
}

func insertMaintenanceContractVersionTx(ctx context.Context, tx pgx.Tx, contractID, tenantID, organizationID, actorID, actorRole string, versionNo int, terms MaintenanceContractTerms, properties []MaintenanceContractPropertySnapshot) (MaintenanceContractVersion, error) {
	id, err := newID()
	if err != nil {
		return MaintenanceContractVersion{}, err
	}
	hash, err := maintenanceContractVersionHash(terms, properties)
	if err != nil {
		return MaintenanceContractVersion{}, err
	}
	serviceScope, err := json.Marshal(terms.ServiceScope)
	if err != nil { return MaintenanceContractVersion{}, err }
	frequency, err := json.Marshal(terms.Frequency)
	if err != nil { return MaintenanceContractVersion{}, err }
	entitlements, err := json.Marshal(terms.Entitlements)
	if err != nil { return MaintenanceContractVersion{}, err }
	limits, err := json.Marshal(terms.Limits)
	if err != nil { return MaintenanceContractVersion{}, err }
	approval, err := json.Marshal(terms.ApprovalRequirements)
	if err != nil { return MaintenanceContractVersion{}, err }
	priceBasis, err := json.Marshal(terms.PriceBasis)
	if err != nil { return MaintenanceContractVersion{}, err }
	cancellation, err := json.Marshal(terms.CancellationTerms)
	if err != nil { return MaintenanceContractVersion{}, err }
	renewal, err := json.Marshal(terms.RenewalTerms)
	if err != nil { return MaintenanceContractVersion{}, err }
	_, err = tx.Exec(ctx, `
		INSERT INTO maintenance_contract_versions(
			id,contract_id,tenant_id,organization_id,version_no,effective_from,effective_until,
			service_scope,frequency,entitlements,limits,approval_requirements,price_basis,
			cancellation_terms,renewal_terms,content_sha256,created_by_identity_id,created_by_identity_role
		) VALUES($1,$2,$3,$4,$5,$6,$7,$8::jsonb,$9::jsonb,$10::jsonb,$11::jsonb,$12::jsonb,$13::jsonb,$14::jsonb,$15::jsonb,$16,$17,$18)
	`, id, contractID, tenantID, organizationID, versionNo, terms.EffectiveFrom, terms.EffectiveUntil,
		serviceScope, frequency, entitlements, limits, approval, priceBasis, cancellation, renewal, hash, actorID, actorRole)
	if err != nil {
		return MaintenanceContractVersion{}, err
	}
	for _, property := range properties {
		_, err = tx.Exec(ctx, `
			INSERT INTO maintenance_contract_version_properties(
				version_id,contract_id,tenant_id,organization_id,property_id,property_code_snapshot,
				property_name_snapshot,country_code_snapshot,region_code_snapshot,city_code_snapshot,area_code_snapshot
			) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		`, id, contractID, tenantID, organizationID, property.ID, property.Code, property.Name,
			property.CountryCode, property.RegionCode, property.CityCode, property.AreaCode)
		if err != nil {
			return MaintenanceContractVersion{}, err
		}
	}
	return MaintenanceContractVersion{
		ID: id, VersionNo: versionNo, Terms: terms, Properties: properties,
		ContentSHA256: hex.EncodeToString(hash), CreatedByIdentityID: actorID, CreatedAt: time.Now().UTC(),
	}, nil
}

func loadMaintenanceContractVersionTx(ctx context.Context, tx pgx.Tx, contractID, tenantID, organizationID, versionID string) (MaintenanceContractVersion, error) {
	var result MaintenanceContractVersion
	var rawScope, rawFrequency, rawEntitlements, rawLimits, rawApproval, rawPrice, rawCancellation, rawRenewal, storedHash []byte
	err := tx.QueryRow(ctx, `
		SELECT id,version_no,effective_from,effective_until,service_scope,frequency,entitlements,limits,
		       approval_requirements,price_basis,cancellation_terms,renewal_terms,content_sha256,
		       created_by_identity_id,created_at
		FROM maintenance_contract_versions
		WHERE id=$1 AND contract_id=$2 AND tenant_id=$3 AND organization_id=$4
	`, versionID, contractID, tenantID, organizationID).Scan(
		&result.ID, &result.VersionNo, &result.Terms.EffectiveFrom, &result.Terms.EffectiveUntil,
		&rawScope, &rawFrequency, &rawEntitlements, &rawLimits, &rawApproval, &rawPrice,
		&rawCancellation, &rawRenewal, &storedHash, &result.CreatedByIdentityID, &result.CreatedAt)
	if err != nil {
		return MaintenanceContractVersion{}, err
	}
	if json.Unmarshal(rawScope, &result.Terms.ServiceScope) != nil ||
		json.Unmarshal(rawFrequency, &result.Terms.Frequency) != nil ||
		json.Unmarshal(rawEntitlements, &result.Terms.Entitlements) != nil ||
		json.Unmarshal(rawLimits, &result.Terms.Limits) != nil ||
		json.Unmarshal(rawApproval, &result.Terms.ApprovalRequirements) != nil ||
		json.Unmarshal(rawPrice, &result.Terms.PriceBasis) != nil ||
		json.Unmarshal(rawCancellation, &result.Terms.CancellationTerms) != nil ||
		json.Unmarshal(rawRenewal, &result.Terms.RenewalTerms) != nil {
		return MaintenanceContractVersion{}, ErrMaintenanceContractSnapshotConflict
	}
	rows, err := tx.Query(ctx, `
		SELECT property_id,property_code_snapshot,property_name_snapshot,country_code_snapshot,
		       region_code_snapshot,city_code_snapshot,area_code_snapshot
		FROM maintenance_contract_version_properties
		WHERE version_id=$1 AND contract_id=$2 AND tenant_id=$3 AND organization_id=$4
		ORDER BY property_code_snapshot,property_id
	`, versionID, contractID, tenantID, organizationID)
	if err != nil {
		return MaintenanceContractVersion{}, err
	}
	result.Properties = make([]MaintenanceContractPropertySnapshot, 0)
	for rows.Next() {
		var property MaintenanceContractPropertySnapshot
		if err = rows.Scan(&property.ID, &property.Code, &property.Name, &property.CountryCode, &property.RegionCode, &property.CityCode, &property.AreaCode); err != nil {
			rows.Close()
			return MaintenanceContractVersion{}, err
		}
		result.Properties = append(result.Properties, property)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return MaintenanceContractVersion{}, err
	}
	rows.Close()
	hash, err := maintenanceContractVersionHash(result.Terms, result.Properties)
	if err != nil || !bytes.Equal(hash, storedHash) {
		return MaintenanceContractVersion{}, ErrMaintenanceContractSnapshotConflict
	}
	result.ContentSHA256 = hex.EncodeToString(storedHash)
	return result, nil
}

func loadMaintenanceContractDetailTx(ctx context.Context, tx pgx.Tx, tenantID, organizationID, contractID string) (MaintenanceContractDetail, error) {
	var result MaintenanceContractDetail
	var effectiveUntil *time.Time
	err := tx.QueryRow(ctx, `
		SELECT c.id,c.tenant_id,c.organization_id,c.contract_code,c.state,c.current_version_id,
		       v.version_no,v.effective_from,v.effective_until,
		       (SELECT count(*) FROM maintenance_contract_version_properties p WHERE p.version_id=v.id),
		       c.created_at,c.updated_at
		FROM maintenance_contracts c
		JOIN maintenance_contract_versions v ON v.id=c.current_version_id AND v.contract_id=c.id
		 AND v.tenant_id=c.tenant_id AND v.organization_id=c.organization_id
		WHERE c.id=$1 AND c.tenant_id=$2 AND c.organization_id=$3
	`, contractID, tenantID, organizationID).Scan(
		&result.Contract.ID, &result.Contract.TenantID, &result.Contract.OrganizationID,
		&result.Contract.ContractCode, &result.Contract.State, &result.Contract.CurrentVersionID,
		&result.Contract.CurrentVersionNo, &result.Contract.EffectiveFrom, &effectiveUntil,
		&result.Contract.PropertyCount, &result.Contract.CreatedAt, &result.Contract.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return MaintenanceContractDetail{}, ErrMaintenanceContractNotFound
	}
	if err != nil {
		return MaintenanceContractDetail{}, err
	}
	result.Contract.EffectiveUntil = effectiveUntil
	result.CurrentVersion, err = loadMaintenanceContractVersionTx(ctx, tx, contractID, tenantID, organizationID, result.Contract.CurrentVersionID)
	return result, err
}

func maintenanceContractRequestHash(value any) ([]byte, error) {
	return serviceHash(value)
}

func requireMaintenanceContractIdempotencyKey(key string) (string, []byte, error) {
	key = strings.TrimSpace(key)
	if len(key) < 8 || len(key) > 200 {
		return "", nil, ErrMaintenanceContractInput
	}
	return key, serviceKeyHash(key), nil
}

func maintenanceContractConflict(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return ErrMaintenanceContractConflict
	}
	return err
}

func (s *Store) CreateMaintenanceContract(ctx context.Context, actorID, tenantID, organizationID, idempotencyKey string, in CreateMaintenanceContractInput) (MaintenanceContractCommandResult, error) {
	in.ContractCode = strings.TrimSpace(in.ContractCode)
	if !maintenanceContractCodePattern.MatchString(in.ContractCode) {
		return MaintenanceContractCommandResult{}, ErrMaintenanceContractInput
	}
	propertyIDs, err := normalizeMaintenanceContractPropertyIDs(in.PropertyIDs)
	if err != nil { return MaintenanceContractCommandResult{}, err }
	terms, err := normalizeMaintenanceContractTerms(in.Terms)
	if err != nil { return MaintenanceContractCommandResult{}, err }
	_, keyHash, err := requireMaintenanceContractIdempotencyKey(idempotencyKey)
	if err != nil { return MaintenanceContractCommandResult{}, err }
	requestHash, err := maintenanceContractRequestHash(struct {
		ContractCode string `json:"contract_code"`
		PropertyIDs []string `json:"property_ids"`
		Terms MaintenanceContractTerms `json:"terms"`
	}{in.ContractCode, propertyIDs, terms})
	if err != nil { return MaintenanceContractCommandResult{}, err }

	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return MaintenanceContractCommandResult{}, err }
	defer tx.Rollback(ctx)
	actorRole, actorIdentityRole, err := lockMaintenanceContractActorTx(ctx, tx, actorID, tenantID, organizationID, true)
	if err != nil { return MaintenanceContractCommandResult{}, err }
	if err = requireMaintenanceContractWriter(actorRole); err != nil { return MaintenanceContractCommandResult{}, err }
	if err = lockMaintenanceContractCommandTx(ctx, tx, tenantID, organizationID, actorID, "create", keyHash); err != nil { return MaintenanceContractCommandResult{}, err }
	if priorID, _, found, lookupErr := findMaintenanceContractCommandTx(ctx, tx, tenantID, organizationID, actorID, "create", keyHash, requestHash); lookupErr != nil {
		return MaintenanceContractCommandResult{}, lookupErr
	} else if found {
		detail, loadErr := loadMaintenanceContractDetailTx(ctx, tx, tenantID, organizationID, priorID)
		if loadErr != nil { return MaintenanceContractCommandResult{}, loadErr }
		if err = tx.Commit(ctx); err != nil { return MaintenanceContractCommandResult{}, err }
		return MaintenanceContractCommandResult{Contract: detail, Replayed: true}, nil
	}

	if err = validateMaintenanceContractScopeTx(ctx, tx, terms.ServiceScope); err != nil { return MaintenanceContractCommandResult{}, err }
	properties, err := loadActiveMaintenanceContractPropertiesTx(ctx, tx, tenantID, organizationID, propertyIDs, terms.ServiceScope)
	if err != nil { return MaintenanceContractCommandResult{}, err }
	terms.PriceBasis, err = resolveMaintenanceContractPriceBasisTx(ctx, tx, terms)
	if err != nil { return MaintenanceContractCommandResult{}, err }

	contractID, err := newID()
	if err != nil { return MaintenanceContractCommandResult{}, err }
	_, err = tx.Exec(ctx, `
		INSERT INTO maintenance_contracts(id,tenant_id,organization_id,contract_code,state,created_by_identity_id,created_by_identity_role)
		VALUES($1,$2,$3,$4,'draft',$5,$6)
	`, contractID, tenantID, organizationID, in.ContractCode, actorID, actorIdentityRole)
	if err != nil { return MaintenanceContractCommandResult{}, maintenanceContractConflict(err) }
	version, err := insertMaintenanceContractVersionTx(ctx, tx, contractID, tenantID, organizationID, actorID, actorIdentityRole, 1, terms, properties)
	if err != nil { return MaintenanceContractCommandResult{}, err }
	state := "active"
	if *terms.ApprovalRequirements.Required { state = "pending_approval" }
	if _, err = tx.Exec(ctx, "SELECT set_config('app.maintenance_contract_transition','enabled',true)"); err != nil { return MaintenanceContractCommandResult{}, err }
	if _, err = tx.Exec(ctx, `
		UPDATE maintenance_contracts SET current_version_id=$1,state=$2,updated_at=now()
		WHERE id=$3 AND tenant_id=$4 AND organization_id=$5 AND state='draft'
	`, version.ID, state, contractID, tenantID, organizationID); err != nil {
		return MaintenanceContractCommandResult{}, err
	}
	details := map[string]any{"contract_id": contractID, "version_id": version.ID, "version_no": 1, "state": state, "property_count": len(properties)}
	if err = appendMaintenanceContractAuditTx(ctx, tx, contractID, version.ID, tenantID, organizationID, actorID, actorIdentityRole, "created", "", details); err != nil { return MaintenanceContractCommandResult{}, err }
	if err = appendMaintenanceContractDomainEventTx(ctx, tx, tenantID, contractID, "b2b.maintenance_contract.created", details); err != nil { return MaintenanceContractCommandResult{}, err }
	if err = insertMaintenanceContractCommandTx(ctx, tx, tenantID, organizationID, actorID, actorIdentityRole, "create", keyHash, requestHash, contractID, version.ID); err != nil { return MaintenanceContractCommandResult{}, maintenanceContractConflict(err) }
	detail, err := loadMaintenanceContractDetailTx(ctx, tx, tenantID, organizationID, contractID)
	if err != nil { return MaintenanceContractCommandResult{}, err }
	if err = tx.Commit(ctx); err != nil { return MaintenanceContractCommandResult{}, err }
	return MaintenanceContractCommandResult{Contract: detail}, nil
}

func (s *Store) ReviseMaintenanceContract(ctx context.Context, actorID, tenantID, organizationID, contractID, idempotencyKey string, in ReviseMaintenanceContractInput) (MaintenanceContractCommandResult, error) {
	in.ExpectedVersionID = strings.TrimSpace(in.ExpectedVersionID)
	if in.ExpectedVersionID == "" { return MaintenanceContractCommandResult{}, ErrMaintenanceContractInput }
	propertyIDs, err := normalizeMaintenanceContractPropertyIDs(in.PropertyIDs)
	if err != nil { return MaintenanceContractCommandResult{}, err }
	terms, err := normalizeMaintenanceContractTerms(in.Terms)
	if err != nil { return MaintenanceContractCommandResult{}, err }
	_, keyHash, err := requireMaintenanceContractIdempotencyKey(idempotencyKey)
	if err != nil { return MaintenanceContractCommandResult{}, err }
	requestHash, err := maintenanceContractRequestHash(struct {
		ContractID string `json:"contract_id"`
		ExpectedVersionID string `json:"expected_version_id"`
		PropertyIDs []string `json:"property_ids"`
		Terms MaintenanceContractTerms `json:"terms"`
	}{contractID, in.ExpectedVersionID, propertyIDs, terms})
	if err != nil { return MaintenanceContractCommandResult{}, err }

	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return MaintenanceContractCommandResult{}, err }
	defer tx.Rollback(ctx)
	actorRole, actorIdentityRole, err := lockMaintenanceContractActorTx(ctx, tx, actorID, tenantID, organizationID, true)
	if err != nil { return MaintenanceContractCommandResult{}, err }
	if err = requireMaintenanceContractWriter(actorRole); err != nil { return MaintenanceContractCommandResult{}, err }
	if err = lockMaintenanceContractCommandTx(ctx, tx, tenantID, organizationID, actorID, "revise", keyHash); err != nil { return MaintenanceContractCommandResult{}, err }
	if priorID, _, found, lookupErr := findMaintenanceContractCommandTx(ctx, tx, tenantID, organizationID, actorID, "revise", keyHash, requestHash); lookupErr != nil {
		return MaintenanceContractCommandResult{}, lookupErr
	} else if found {
		detail, loadErr := loadMaintenanceContractDetailTx(ctx, tx, tenantID, organizationID, priorID)
		if loadErr != nil { return MaintenanceContractCommandResult{}, loadErr }
		if err = tx.Commit(ctx); err != nil { return MaintenanceContractCommandResult{}, err }
		return MaintenanceContractCommandResult{Contract: detail, Replayed: true}, nil
	}
	var state, currentVersionID string
	err = tx.QueryRow(ctx, `
		SELECT state,current_version_id FROM maintenance_contracts
		WHERE id=$1 AND tenant_id=$2 AND organization_id=$3 FOR UPDATE
	`, contractID, tenantID, organizationID).Scan(&state, &currentVersionID)
	if errors.Is(err, pgx.ErrNoRows) { return MaintenanceContractCommandResult{}, ErrMaintenanceContractNotFound }
	if err != nil { return MaintenanceContractCommandResult{}, err }
	if state != "active" || currentVersionID != in.ExpectedVersionID { return MaintenanceContractCommandResult{}, ErrMaintenanceContractConflict }
	previous, err := loadMaintenanceContractVersionTx(ctx, tx, contractID, tenantID, organizationID, currentVersionID)
	if err != nil { return MaintenanceContractCommandResult{}, err }
	if !terms.EffectiveFrom.After(previous.Terms.EffectiveFrom) ||
		(previous.Terms.EffectiveUntil != nil && terms.EffectiveFrom.Before(*previous.Terms.EffectiveUntil)) {
		return MaintenanceContractCommandResult{}, ErrMaintenanceContractInput
	}
	if err = validateMaintenanceContractScopeTx(ctx, tx, terms.ServiceScope); err != nil { return MaintenanceContractCommandResult{}, err }
	properties, err := loadActiveMaintenanceContractPropertiesTx(ctx, tx, tenantID, organizationID, propertyIDs, terms.ServiceScope)
	if err != nil { return MaintenanceContractCommandResult{}, err }
	terms.PriceBasis, err = resolveMaintenanceContractPriceBasisTx(ctx, tx, terms)
	if err != nil { return MaintenanceContractCommandResult{}, err }
	var versionNo int
	if err = tx.QueryRow(ctx, "SELECT COALESCE(MAX(version_no),0)+1 FROM maintenance_contract_versions WHERE contract_id=$1", contractID).Scan(&versionNo); err != nil { return MaintenanceContractCommandResult{}, err }
	version, err := insertMaintenanceContractVersionTx(ctx, tx, contractID, tenantID, organizationID, actorID, actorIdentityRole, versionNo, terms, properties)
	if err != nil { return MaintenanceContractCommandResult{}, err }
	nextState := "active"
	if *terms.ApprovalRequirements.Required { nextState = "pending_approval" }
	if _, err = tx.Exec(ctx, "SELECT set_config('app.maintenance_contract_transition','enabled',true)"); err != nil { return MaintenanceContractCommandResult{}, err }
	if _, err = tx.Exec(ctx, `
		UPDATE maintenance_contracts SET current_version_id=$1,state=$2,updated_at=now()
		WHERE id=$3 AND tenant_id=$4 AND organization_id=$5 AND current_version_id=$6
	`, version.ID, nextState, contractID, tenantID, organizationID, currentVersionID); err != nil { return MaintenanceContractCommandResult{}, err }
	details := map[string]any{"contract_id": contractID, "version_id": version.ID, "version_no": versionNo, "state": nextState, "property_count": len(properties), "previous_version_id": currentVersionID}
	if err = appendMaintenanceContractAuditTx(ctx, tx, contractID, version.ID, tenantID, organizationID, actorID, actorIdentityRole, "revised", "", details); err != nil { return MaintenanceContractCommandResult{}, err }
	if err = appendMaintenanceContractDomainEventTx(ctx, tx, tenantID, contractID, "b2b.maintenance_contract.revised", details); err != nil { return MaintenanceContractCommandResult{}, err }
	if err = insertMaintenanceContractCommandTx(ctx, tx, tenantID, organizationID, actorID, actorIdentityRole, "revise", keyHash, requestHash, contractID, version.ID); err != nil { return MaintenanceContractCommandResult{}, maintenanceContractConflict(err) }
	detail, err := loadMaintenanceContractDetailTx(ctx, tx, tenantID, organizationID, contractID)
	if err != nil { return MaintenanceContractCommandResult{}, err }
	if err = tx.Commit(ctx); err != nil { return MaintenanceContractCommandResult{}, err }
	return MaintenanceContractCommandResult{Contract: detail}, nil
}

func (s *Store) ApproveMaintenanceContract(ctx context.Context, actorID, tenantID, organizationID, contractID, idempotencyKey string, in MaintenanceContractVersionCommandInput) (MaintenanceContractCommandResult, error) {
	in.ExpectedVersionID = strings.TrimSpace(in.ExpectedVersionID)
	if in.ExpectedVersionID == "" { return MaintenanceContractCommandResult{}, ErrMaintenanceContractInput }
	_, keyHash, err := requireMaintenanceContractIdempotencyKey(idempotencyKey)
	if err != nil { return MaintenanceContractCommandResult{}, err }
	requestHash, err := maintenanceContractRequestHash(struct { ContractID string `json:"contract_id"`; ExpectedVersionID string `json:"expected_version_id"` }{contractID, in.ExpectedVersionID})
	if err != nil { return MaintenanceContractCommandResult{}, err }
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return MaintenanceContractCommandResult{}, err }
	defer tx.Rollback(ctx)
	actorRole, actorIdentityRole, err := lockMaintenanceContractActorTx(ctx, tx, actorID, tenantID, organizationID, true)
	if err != nil { return MaintenanceContractCommandResult{}, err }
	if err = requireMaintenanceContractWriter(actorRole); err != nil { return MaintenanceContractCommandResult{}, err }
	if err = lockMaintenanceContractCommandTx(ctx, tx, tenantID, organizationID, actorID, "approve", keyHash); err != nil { return MaintenanceContractCommandResult{}, err }
	if priorID, _, found, lookupErr := findMaintenanceContractCommandTx(ctx, tx, tenantID, organizationID, actorID, "approve", keyHash, requestHash); lookupErr != nil {
		return MaintenanceContractCommandResult{}, lookupErr
	} else if found {
		detail, loadErr := loadMaintenanceContractDetailTx(ctx, tx, tenantID, organizationID, priorID)
		if loadErr != nil { return MaintenanceContractCommandResult{}, loadErr }
		if err = tx.Commit(ctx); err != nil { return MaintenanceContractCommandResult{}, err }
		return MaintenanceContractCommandResult{Contract: detail, Replayed: true}, nil
	}
	var state, currentVersionID string
	err = tx.QueryRow(ctx, "SELECT state,current_version_id FROM maintenance_contracts WHERE id=$1 AND tenant_id=$2 AND organization_id=$3 FOR UPDATE", contractID, tenantID, organizationID).Scan(&state, &currentVersionID)
	if errors.Is(err, pgx.ErrNoRows) { return MaintenanceContractCommandResult{}, ErrMaintenanceContractNotFound }
	if err != nil { return MaintenanceContractCommandResult{}, err }
	if state != "pending_approval" || currentVersionID != in.ExpectedVersionID { return MaintenanceContractCommandResult{}, ErrMaintenanceContractConflict }
	version, err := loadMaintenanceContractVersionTx(ctx, tx, contractID, tenantID, organizationID, currentVersionID)
	if err != nil { return MaintenanceContractCommandResult{}, err }
	if version.Terms.ApprovalRequirements.Required == nil || !*version.Terms.ApprovalRequirements.Required {
		return MaintenanceContractCommandResult{}, ErrMaintenanceContractConflict
	}
	authorizedApprover := false
	for _, role := range version.Terms.ApprovalRequirements.ApproverRoles {
		if role == actorRole { authorizedApprover = true; break }
	}
	if !authorizedApprover { return MaintenanceContractCommandResult{}, ErrMaintenanceContractForbidden }
	approvalID, err := newID()
	if err != nil { return MaintenanceContractCommandResult{}, err }
	_, err = tx.Exec(ctx, `
		INSERT INTO maintenance_contract_approvals(id,contract_id,version_id,tenant_id,organization_id,approved_by_identity_id,approved_by_identity_role)
		VALUES($1,$2,$3,$4,$5,$6,$7)
	`, approvalID, contractID, currentVersionID, tenantID, organizationID, actorID, actorIdentityRole)
	if err != nil { return MaintenanceContractCommandResult{}, maintenanceContractConflict(err) }
	if _, err = tx.Exec(ctx, "SELECT set_config('app.maintenance_contract_transition','enabled',true)"); err != nil { return MaintenanceContractCommandResult{}, err }
	if _, err = tx.Exec(ctx, "UPDATE maintenance_contracts SET state='active',updated_at=now() WHERE id=$1 AND tenant_id=$2 AND organization_id=$3 AND state='pending_approval'", contractID, tenantID, organizationID); err != nil { return MaintenanceContractCommandResult{}, err }
	details := map[string]any{"contract_id": contractID, "version_id": currentVersionID, "version_no": version.VersionNo, "state": "active"}
	if err = appendMaintenanceContractAuditTx(ctx, tx, contractID, currentVersionID, tenantID, organizationID, actorID, actorIdentityRole, "approved", "", details); err != nil { return MaintenanceContractCommandResult{}, err }
	if err = appendMaintenanceContractDomainEventTx(ctx, tx, tenantID, contractID, "b2b.maintenance_contract.approved", details); err != nil { return MaintenanceContractCommandResult{}, err }
	if err = insertMaintenanceContractCommandTx(ctx, tx, tenantID, organizationID, actorID, actorIdentityRole, "approve", keyHash, requestHash, contractID, currentVersionID); err != nil { return MaintenanceContractCommandResult{}, maintenanceContractConflict(err) }
	detail, err := loadMaintenanceContractDetailTx(ctx, tx, tenantID, organizationID, contractID)
	if err != nil { return MaintenanceContractCommandResult{}, err }
	if err = tx.Commit(ctx); err != nil { return MaintenanceContractCommandResult{}, err }
	return MaintenanceContractCommandResult{Contract: detail}, nil
}

func (s *Store) SuspendMaintenanceContract(ctx context.Context, actorID, tenantID, organizationID, contractID, idempotencyKey string, in MaintenanceContractReasonCommandInput) (MaintenanceContractCommandResult, error) {
	return s.transitionMaintenanceContract(ctx, actorID, tenantID, organizationID, contractID, idempotencyKey, in, "suspend")
}

func (s *Store) TerminateMaintenanceContract(ctx context.Context, actorID, tenantID, organizationID, contractID, idempotencyKey string, in MaintenanceContractReasonCommandInput) (MaintenanceContractCommandResult, error) {
	return s.transitionMaintenanceContract(ctx, actorID, tenantID, organizationID, contractID, idempotencyKey, in, "terminate")
}

func (s *Store) transitionMaintenanceContract(ctx context.Context, actorID, tenantID, organizationID, contractID, idempotencyKey string, in MaintenanceContractReasonCommandInput, commandType string) (MaintenanceContractCommandResult, error) {
	in.ExpectedVersionID = strings.TrimSpace(in.ExpectedVersionID)
	in.ReasonCode = strings.TrimSpace(in.ReasonCode)
	if in.ExpectedVersionID == "" || !serviceBillingReasonPattern.MatchString(in.ReasonCode) {
		return MaintenanceContractCommandResult{}, ErrMaintenanceContractInput
	}
	_, keyHash, err := requireMaintenanceContractIdempotencyKey(idempotencyKey)
	if err != nil { return MaintenanceContractCommandResult{}, err }
	requestHash, err := maintenanceContractRequestHash(struct {
		ContractID string `json:"contract_id"`
		ExpectedVersionID string `json:"expected_version_id"`
		ReasonCode string `json:"reason_code"`
	}{contractID, in.ExpectedVersionID, in.ReasonCode})
	if err != nil { return MaintenanceContractCommandResult{}, err }
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return MaintenanceContractCommandResult{}, err }
	defer tx.Rollback(ctx)
	actorRole, actorIdentityRole, err := lockMaintenanceContractActorTx(ctx, tx, actorID, tenantID, organizationID, true)
	if err != nil { return MaintenanceContractCommandResult{}, err }
	if err = requireMaintenanceContractWriter(actorRole); err != nil { return MaintenanceContractCommandResult{}, err }
	if err = lockMaintenanceContractCommandTx(ctx, tx, tenantID, organizationID, actorID, commandType, keyHash); err != nil { return MaintenanceContractCommandResult{}, err }
	if priorID, _, found, lookupErr := findMaintenanceContractCommandTx(ctx, tx, tenantID, organizationID, actorID, commandType, keyHash, requestHash); lookupErr != nil {
		return MaintenanceContractCommandResult{}, lookupErr
	} else if found {
		detail, loadErr := loadMaintenanceContractDetailTx(ctx, tx, tenantID, organizationID, priorID)
		if loadErr != nil { return MaintenanceContractCommandResult{}, loadErr }
		if err = tx.Commit(ctx); err != nil { return MaintenanceContractCommandResult{}, err }
		return MaintenanceContractCommandResult{Contract: detail, Replayed: true}, nil
	}
	var state, currentVersionID string
	err = tx.QueryRow(ctx, "SELECT state,current_version_id FROM maintenance_contracts WHERE id=$1 AND tenant_id=$2 AND organization_id=$3 FOR UPDATE", contractID, tenantID, organizationID).Scan(&state, &currentVersionID)
	if errors.Is(err, pgx.ErrNoRows) { return MaintenanceContractCommandResult{}, ErrMaintenanceContractNotFound }
	if err != nil { return MaintenanceContractCommandResult{}, err }
	if currentVersionID != in.ExpectedVersionID { return MaintenanceContractCommandResult{}, ErrMaintenanceContractConflict }
	nextState := ""
	action := ""
	if commandType == "suspend" {
		if state != "active" { return MaintenanceContractCommandResult{}, ErrMaintenanceContractConflict }
		nextState, action = "suspended", "suspended"
	} else {
		if state == "terminated" { return MaintenanceContractCommandResult{}, ErrMaintenanceContractConflict }
		nextState, action = "terminated", "terminated"
	}
	version, err := loadMaintenanceContractVersionTx(ctx, tx, contractID, tenantID, organizationID, currentVersionID)
	if err != nil { return MaintenanceContractCommandResult{}, err }
	if _, err = tx.Exec(ctx, "SELECT set_config('app.maintenance_contract_transition','enabled',true)"); err != nil { return MaintenanceContractCommandResult{}, err }
	if commandType == "suspend" {
		_, err = tx.Exec(ctx, "UPDATE maintenance_contracts SET state='suspended',suspended_at=now(),updated_at=now() WHERE id=$1 AND tenant_id=$2 AND organization_id=$3 AND state='active'", contractID, tenantID, organizationID)
	} else {
		_, err = tx.Exec(ctx, "UPDATE maintenance_contracts SET state='terminated',suspended_at=NULL,terminated_at=now(),updated_at=now() WHERE id=$1 AND tenant_id=$2 AND organization_id=$3 AND state<>'terminated'", contractID, tenantID, organizationID)
	}
	if err != nil { return MaintenanceContractCommandResult{}, err }
	details := map[string]any{"contract_id": contractID, "version_id": currentVersionID, "version_no": version.VersionNo, "state": nextState, "reason_code": in.ReasonCode}
	if err = appendMaintenanceContractAuditTx(ctx, tx, contractID, currentVersionID, tenantID, organizationID, actorID, actorIdentityRole, action, in.ReasonCode, details); err != nil { return MaintenanceContractCommandResult{}, err }
	eventType := "b2b.maintenance_contract." + commandType + "d"
	if commandType == "suspend" { eventType = "b2b.maintenance_contract.suspended" }
	if err = appendMaintenanceContractDomainEventTx(ctx, tx, tenantID, contractID, eventType, details); err != nil { return MaintenanceContractCommandResult{}, err }
	if err = insertMaintenanceContractCommandTx(ctx, tx, tenantID, organizationID, actorID, actorIdentityRole, commandType, keyHash, requestHash, contractID, currentVersionID); err != nil { return MaintenanceContractCommandResult{}, maintenanceContractConflict(err) }
	detail, err := loadMaintenanceContractDetailTx(ctx, tx, tenantID, organizationID, contractID)
	if err != nil { return MaintenanceContractCommandResult{}, err }
	if err = tx.Commit(ctx); err != nil { return MaintenanceContractCommandResult{}, err }
	return MaintenanceContractCommandResult{Contract: detail}, nil
}

func (s *Store) GetMaintenanceContractForIdentity(ctx context.Context, actorID, tenantID, organizationID, contractID string) (MaintenanceContractDetail, error) {
	if strings.TrimSpace(actorID) == "" || strings.TrimSpace(tenantID) == "" || strings.TrimSpace(organizationID) == "" || strings.TrimSpace(contractID) == "" {
		return MaintenanceContractDetail{}, ErrMaintenanceContractNotFound
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil { return MaintenanceContractDetail{}, err }
	defer tx.Rollback(ctx)
	role, _, err := lockMaintenanceContractActorTx(ctx, tx, actorID, tenantID, organizationID, false)
	if err != nil { return MaintenanceContractDetail{}, err }
	if err = requireMaintenanceContractManager(role); err != nil { return MaintenanceContractDetail{}, err }
	detail, err := loadMaintenanceContractDetailTx(ctx, tx, tenantID, organizationID, contractID)
	if err != nil { return MaintenanceContractDetail{}, err }
	if err = tx.Commit(ctx); err != nil { return MaintenanceContractDetail{}, err }
	return detail, nil
}

func (s *Store) GetMaintenanceContractVersionForIdentity(ctx context.Context, actorID, tenantID, organizationID, contractID, versionID string) (MaintenanceContractVersion, error) {
	if strings.TrimSpace(actorID) == "" || strings.TrimSpace(tenantID) == "" || strings.TrimSpace(organizationID) == "" || strings.TrimSpace(contractID) == "" || strings.TrimSpace(versionID) == "" {
		return MaintenanceContractVersion{}, ErrMaintenanceContractNotFound
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil { return MaintenanceContractVersion{}, err }
	defer tx.Rollback(ctx)
	role, _, err := lockMaintenanceContractActorTx(ctx, tx, actorID, tenantID, organizationID, false)
	if err != nil { return MaintenanceContractVersion{}, err }
	if err = requireMaintenanceContractManager(role); err != nil { return MaintenanceContractVersion{}, err }
	var exists bool
	if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM maintenance_contracts WHERE id=$1 AND tenant_id=$2 AND organization_id=$3)", contractID, tenantID, organizationID).Scan(&exists); err != nil { return MaintenanceContractVersion{}, err }
	if !exists { return MaintenanceContractVersion{}, ErrMaintenanceContractNotFound }
	version, err := loadMaintenanceContractVersionTx(ctx, tx, contractID, tenantID, organizationID, versionID)
	if errors.Is(err, pgx.ErrNoRows) { return MaintenanceContractVersion{}, ErrMaintenanceContractNotFound }
	if err != nil { return MaintenanceContractVersion{}, err }
	if err = tx.Commit(ctx); err != nil { return MaintenanceContractVersion{}, err }
	return version, nil
}


func (s *Store) ListMaintenanceContractVersionsForIdentity(ctx context.Context, actorID, tenantID, organizationID, contractID string) ([]MaintenanceContractVersionSummary, error) {
	if strings.TrimSpace(actorID) == "" || strings.TrimSpace(tenantID) == "" ||
		strings.TrimSpace(organizationID) == "" || strings.TrimSpace(contractID) == "" {
		return nil, ErrMaintenanceContractNotFound
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	role, _, err := lockMaintenanceContractActorTx(ctx, tx, actorID, tenantID, organizationID, false)
	if err != nil {
		return nil, err
	}
	if err = requireMaintenanceContractManager(role); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM maintenance_contracts WHERE id=$1 AND tenant_id=$2 AND organization_id=$3)", contractID, tenantID, organizationID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrMaintenanceContractNotFound
	}
	rows, err := tx.Query(ctx, `
		SELECT id,version_no,effective_from,effective_until,content_sha256,created_by_identity_id,created_at
		FROM maintenance_contract_versions
		WHERE contract_id=$1 AND tenant_id=$2 AND organization_id=$3
		ORDER BY version_no DESC
		LIMIT 100
	`, contractID, tenantID, organizationID)
	if err != nil {
		return nil, err
	}
	items := make([]MaintenanceContractVersionSummary, 0)
	for rows.Next() {
		var item MaintenanceContractVersionSummary
		var contentHash []byte
		if err = rows.Scan(&item.ID, &item.VersionNo, &item.EffectiveFrom, &item.EffectiveUntil,
			&contentHash, &item.CreatedByIdentityID, &item.CreatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		item.ContentSHA256 = hex.EncodeToString(contentHash)
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return items, nil
}

func (s *Store) ListMaintenanceContractsForIdentity(ctx context.Context, actorID, tenantID, organizationID string) ([]MaintenanceContractSummary, error) {
	if strings.TrimSpace(actorID) == "" || strings.TrimSpace(tenantID) == "" || strings.TrimSpace(organizationID) == "" {
		return nil, ErrMaintenanceContractNotFound
	}
	var actorRole string
	if err := s.DB.QueryRow(ctx, `
		SELECT om.role,om.identity_role
		FROM organizations o
		JOIN organization_memberships om ON om.organization_id=o.id AND om.tenant_id=o.tenant_id
		JOIN identity_memberships im ON im.identity_id=om.identity_id AND im.tenant_id=om.tenant_id
		 AND im.role=om.identity_role AND im.status='active'
		WHERE o.id=$1 AND o.tenant_id=$2 AND o.status='active'
		  AND om.identity_id=$3 AND om.status='active'
	`, organizationID, tenantID, actorID).Scan(&actorRole, new(string)); err != nil {
		if errors.Is(err, pgx.ErrNoRows) { return nil, ErrMaintenanceContractNotFound }
		return nil, err
	}
	if err := requireMaintenanceContractManager(actorRole); err != nil { return nil, err }
	rows, err := s.DB.Query(ctx, `
		SELECT c.id,c.tenant_id,c.organization_id,c.contract_code,c.state,c.current_version_id,
		       v.version_no,v.effective_from,v.effective_until,
		       (SELECT count(*) FROM maintenance_contract_version_properties p WHERE p.version_id=v.id),
		       c.created_at,c.updated_at
		FROM maintenance_contracts c
		JOIN maintenance_contract_versions v ON v.id=c.current_version_id AND v.contract_id=c.id
		 AND v.tenant_id=c.tenant_id AND v.organization_id=c.organization_id
		WHERE c.tenant_id=$1 AND c.organization_id=$2
		ORDER BY c.created_at DESC,c.id DESC
		LIMIT 100
	`, tenantID, organizationID)
	if err != nil { return nil, err }
	defer rows.Close()
	items := make([]MaintenanceContractSummary, 0)
	for rows.Next() {
		var item MaintenanceContractSummary
		if err = rows.Scan(&item.ID,&item.TenantID,&item.OrganizationID,&item.ContractCode,&item.State,
			&item.CurrentVersionID,&item.CurrentVersionNo,&item.EffectiveFrom,&item.EffectiveUntil,
			&item.PropertyCount,&item.CreatedAt,&item.UpdatedAt); err != nil { return nil, err }
		items = append(items,item)
	}
	if err = rows.Err(); err != nil { return nil, err }
	return items,nil
}
