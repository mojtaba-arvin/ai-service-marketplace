package marketplace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/growth"
)

var (
	ErrServicePackageNotFound = errors.New("service package not found")
	ErrServicePackageExists = errors.New("service package already exists for market and price menu")
	ErrServicePackageVersionNotFound = errors.New("service package version not found")
	ErrServicePackageVersionConflict = errors.New("service package version is not an editable draft")
	ErrServicePackageSnapshotMismatch = errors.New("service package snapshot does not match its published content")
	ErrServicePackageInput = errors.New("invalid service package input")
	ErrServicePackageIdempotencyConflict = errors.New("service package idempotency key reused with different request")
	ErrServiceSubscriptionNotFound = errors.New("service subscription not found")
	ErrServiceSubscriptionStateConflict = errors.New("service subscription state conflict")
	ErrServiceSubscriptionCancelled = errors.New("service subscription has been cancelled")
	ErrServiceSubscriptionIdempotencyConflict = errors.New("service subscription idempotency key reused with different request")
	ErrServiceSubscriptionSnapshotConflict = errors.New("customer approval does not match the presented subscription snapshot")
	ErrServiceSubscriptionApprovalExpired = errors.New("service subscription approval window expired")
	ErrServiceSubscriptionApprovalNotExpired = errors.New("service subscription approval window has not expired")
	ErrServiceSubscriptionBillingDisabled = errors.New("subscription billing execution is disabled")
	ErrServiceSubscriptionBillingIntentConflict = errors.New("billing intent already exists with different content")
	ErrServiceSubscriptionBillingOutcomeConflict = errors.New("billing outcome conflicts with the recorded outcome")
)

var (
	servicePackageCodePattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	servicePackageUnitPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	serviceBillingReasonPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,79}$`)
)

type ServicePackage struct {
	ID string `json:"id"`
	MarketCode string `json:"market_code"`
	PriceMenuID string `json:"price_menu_id"`
	CategoryID string `json:"category_id"`
	ServiceCode string `json:"service_code"`
	CreatedAt time.Time `json:"created_at"`
}

type ServicePackageEntitlement struct {
	Code string `json:"code"`
	Quantity int64 `json:"quantity"`
	Unit string `json:"unit"`
	Limit *int64 `json:"limit,omitempty"`
}

type ServicePackageVersion struct {
	ID string `json:"id"`
	PackageID string `json:"package_id"`
	VersionNo int `json:"version_no"`
	MarketCode string `json:"market_code"`
	PriceMenuID string `json:"price_menu_id"`
	CategoryID string `json:"category_id"`
	ServiceCode string `json:"service_code"`
	PriceVersionID string `json:"price_version_id"`
	AmountMinor int64 `json:"amount_minor"`
	Currency string `json:"currency"`
	BillingIntervalUnit string `json:"billing_interval_unit"`
	BillingIntervalCount int `json:"billing_interval_count"`
	Entitlements []ServicePackageEntitlement `json:"entitlements"`
	ContentSHA256 string `json:"content_sha256"`
	Status string `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	PublishedAt *time.Time `json:"published_at,omitempty"`
}

type ServiceSubscription struct {
	ID string `json:"id"`
	TenantID string `json:"tenant_id"`
	CustomerIdentityID string `json:"customer_identity_id"`
	PackageID string `json:"package_id"`
	PackageVersionID string `json:"package_version_id"`
	PriceVersionID string `json:"price_version_id"`
	State string `json:"state"`
	AmountMinor int64 `json:"amount_minor"`
	Currency string `json:"currency"`
	BillingIntervalUnit string `json:"billing_interval_unit"`
	BillingIntervalCount int `json:"billing_interval_count"`
	Entitlements []ServicePackageEntitlement `json:"entitlements"`
	SnapshotSHA256 string `json:"snapshot_sha256"`
	ApprovalExpiresAt time.Time `json:"approval_expires_at"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type ServiceSubscriptionCommandResult struct {
	Subscription ServiceSubscription `json:"subscription"`
	Replayed bool `json:"replayed"`
}

type ServiceSubscriptionBillingIntent struct {
	ID string `json:"id"`
	TenantID string `json:"tenant_id"`
	RequestedByIdentityID string `json:"requested_by_identity_id"`
	SubscriptionID string `json:"subscription_id"`
	PeriodStart time.Time `json:"period_start"`
	PeriodEnd time.Time `json:"period_end"`
	AmountMinor int64 `json:"amount_minor"`
	Currency string `json:"currency"`
	CreatedAt time.Time `json:"created_at"`
}

type ServiceSubscriptionBillingOutcome struct {
	ID string `json:"id"`
	IntentID string `json:"intent_id"`
	SequenceNo int `json:"sequence_no"`
	Outcome string `json:"outcome"`
	ReasonCode string `json:"reason_code"`
	SourceKind string `json:"source_kind"`
	CreatedAt time.Time `json:"created_at"`
}

type servicePackageContentHashInput struct {
	PackageID string `json:"package_id"`
	VersionNo int `json:"version_no"`
	MarketCode string `json:"market_code"`
	CategoryID string `json:"category_id"`
	ServiceCode string `json:"service_code"`
	PriceVersionID string `json:"price_version_id"`
	AmountMinor int64 `json:"amount_minor"`
	Currency string `json:"currency"`
	BillingIntervalUnit string `json:"billing_interval_unit"`
	BillingIntervalCount int `json:"billing_interval_count"`
	Entitlements []ServicePackageEntitlement `json:"entitlements"`
}

func serviceHash(value any) ([]byte, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(encoded)
	return sum[:], nil
}

func serviceHashHex(value any) (string, error) {
	sum, err := serviceHash(value)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(sum), nil
}

func serviceKeyHash(key string) []byte {
	sum := sha256.Sum256([]byte(key))
	return sum[:]
}

func validateServicePackageEntitlements(items []ServicePackageEntitlement) ([]byte, error) {
	if len(items) == 0 || len(items) > 50 {
		return nil, ErrServicePackageInput
	}
	seen := make(map[string]struct{}, len(items))
	for i := range items {
		items[i].Code = strings.TrimSpace(items[i].Code)
		items[i].Unit = strings.TrimSpace(items[i].Unit)
		if !servicePackageCodePattern.MatchString(items[i].Code) ||
			!servicePackageUnitPattern.MatchString(items[i].Unit) ||
			items[i].Quantity < 1 || items[i].Quantity > 100000 {
			return nil, ErrServicePackageInput
		}
		if _, ok := seen[items[i].Code]; ok {
			return nil, ErrServicePackageInput
		}
		seen[items[i].Code] = struct{}{}
		if items[i].Limit != nil && (*items[i].Limit < items[i].Quantity || *items[i].Limit > 1000000) {
			return nil, ErrServicePackageInput
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Code < items[j].Code })
	encoded, err := json.Marshal(items)
	if err != nil || len(encoded) > 16384 {
		return nil, ErrServicePackageInput
	}
	return encoded, nil
}

func validateServiceBillingInterval(unit string, count int) error {
	switch unit {
	case "day", "week", "month", "year":
	default:
		return ErrServicePackageInput
	}
	if count < 1 || count > 365 {
		return ErrServicePackageInput
	}
	return nil
}

func authorizePlatformCatalogManagerTx(ctx context.Context, tx pgx.Tx, actor Actor) error {
	return authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: platformTenantID}, ActionCatalogManage)
}

func lockServicePackageCommandTx(ctx context.Context, tx pgx.Tx, actor Actor, commandType string, keyHash []byte) error {
	scope := actor.TenantID + ":" + actor.SubjectID + ":" + commandType + ":" + hex.EncodeToString(keyHash)
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "service-package-command:"+scope)
	return err
}

func findServicePackageCommandTx(ctx context.Context, tx pgx.Tx, actor Actor, commandType string, keyHash, requestHash []byte) (string, string, bool, error) {
	var storedHash []byte
	var packageID, versionID string
	err := tx.QueryRow(ctx, "SELECT request_hash,package_id,COALESCE(package_version_id,'') FROM service_package_commands WHERE tenant_id=$1 AND actor_identity_id=$2 AND command_type=$3 AND idempotency_key_hash=$4 FOR SHARE", actor.TenantID, actor.SubjectID, commandType, keyHash).Scan(&storedHash, &packageID, &versionID)
	if errors.Is(err, pgx.ErrNoRows) { return "", "", false, nil }
	if err != nil { return "", "", false, err }
	if !bytes.Equal(storedHash, requestHash) { return "", "", false, ErrServicePackageIdempotencyConflict }
	return packageID, versionID, true, nil
}

func insertServicePackageCommandTx(ctx context.Context, tx pgx.Tx, actor Actor, commandType string, keyHash, requestHash []byte, packageID, versionID string) error {
	id, err := newID()
	if err != nil { return err }
	var version any
	if versionID != "" { version = versionID }
	_, err = tx.Exec(ctx, "INSERT INTO service_package_commands(id,tenant_id,actor_identity_id,command_type,idempotency_key_hash,request_hash,package_id,package_version_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8)", id, actor.TenantID, actor.SubjectID, commandType, keyHash, requestHash, packageID, version)
	return err
}

func loadServicePackageTx(ctx context.Context, tx pgx.Tx, packageID string) (ServicePackage, error) {
	var result ServicePackage
	err := tx.QueryRow(ctx, "SELECT p.id,p.market_code,p.price_menu_id,m.category_id,m.service_code,p.created_at FROM service_packages p JOIN service_price_menus m ON m.id=p.price_menu_id WHERE p.id=$1", packageID).Scan(&result.ID,&result.MarketCode,&result.PriceMenuID,&result.CategoryID,&result.ServiceCode,&result.CreatedAt)
	return result, err
}

func validatePackageMarketScopeTx(ctx context.Context, tx pgx.Tx, marketCode, menuID string) (string, string, string, error) {
	var currency, categoryID, serviceCode string
	var activeVersionID *string
	err := tx.QueryRow(ctx, `
		SELECT mk.currency, m.category_id, m.service_code, m.active_version_id
		FROM markets mk
		JOIN service_price_menus m ON m.id=$2
		WHERE mk.code=$1 AND mk.enabled=true
		FOR SHARE OF mk,m
	`, marketCode, menuID).Scan(&currency, &categoryID, &serviceCode, &activeVersionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", "", ErrMarketUnavailable
	}
	if err != nil {
		return "", "", "", err
	}
	if activeVersionID == nil {
		return "", "", "", ErrPriceUnavailable
	}
	enabled, err := categoryAvailableForOrder(ctx, tx, categoryID)
	if err != nil {
		return "", "", "", err
	}
	if !enabled {
		return "", "", "", ErrPriceUnavailable
	}
	var visible bool
	err = tx.QueryRow(ctx, `
		SELECT visible FROM market_category_visibility
		WHERE market_code=$1 AND category_id=$2
		FOR SHARE
	`, marketCode, categoryID).Scan(&visible)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !visible) {
		return "", "", "", ErrPriceUnavailable
	}
	if err != nil {
		return "", "", "", err
	}
	return currency, categoryID, serviceCode, nil
}

func requireCurrentPackagePriceVersionTx(ctx context.Context, tx pgx.Tx, menuID, priceVersionID string) error {
	var current bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM service_price_menus WHERE id=$1 AND active_version_id=$2)", menuID, priceVersionID).Scan(&current); err != nil {
		return err
	}
	if !current { return ErrPriceUnavailable }
	return nil
}

func (s *Store) CreateServicePackage(ctx context.Context, actor Actor, marketCode, priceMenuID, idempotencyKey string) (ServicePackage, error) {
	marketCode = strings.ToUpper(strings.TrimSpace(marketCode))
	priceMenuID = strings.TrimSpace(priceMenuID)
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	if marketCode == "" || priceMenuID == "" || idempotencyKey == "" || len(idempotencyKey) > 200 {
		return ServicePackage{}, ErrServicePackageInput
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return ServicePackage{}, err
	}
	defer tx.Rollback(ctx)
	if err = authorizePlatformCatalogManagerTx(ctx, tx, actor); err != nil {
		return ServicePackage{}, err
	}
	keyHash := serviceKeyHash(idempotencyKey)
	requestHash, err := serviceHash(struct { MarketCode string `json:"market_code"`; PriceMenuID string `json:"price_menu_id"` }{marketCode, priceMenuID})
	if err != nil { return ServicePackage{}, err }
	if err = lockServicePackageCommandTx(ctx, tx, actor, "create_package", keyHash); err != nil { return ServicePackage{}, err }
	if priorPackageID, _, found, lookupErr := findServicePackageCommandTx(ctx, tx, actor, "create_package", keyHash, requestHash); lookupErr != nil {
		return ServicePackage{}, lookupErr
	} else if found {
		result, loadErr := loadServicePackageTx(ctx, tx, priorPackageID)
		if loadErr != nil { return ServicePackage{}, loadErr }
		if err = tx.Commit(ctx); err != nil { return ServicePackage{}, err }
		return result, nil
	}
	_, categoryID, serviceCode, err := validatePackageMarketScopeTx(ctx, tx, marketCode, priceMenuID)
	if err != nil {
		return ServicePackage{}, err
	}
	id, err := newID()
	if err != nil {
		return ServicePackage{}, err
	}
	var result ServicePackage
	err = tx.QueryRow(ctx, `
		INSERT INTO service_packages(id,market_code,price_menu_id,created_by_identity_id)
		VALUES($1,$2,$3,$4)
		RETURNING id,market_code,price_menu_id,created_at
	`, id, marketCode, priceMenuID, actor.SubjectID).Scan(
		&result.ID, &result.MarketCode, &result.PriceMenuID, &result.CreatedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ServicePackage{}, ErrServicePackageExists
		}
		return ServicePackage{}, fmt.Errorf("create service package: %w", err)
	}
	result.CategoryID = categoryID
	result.ServiceCode = serviceCode
	if err = insertServicePackageCommandTx(ctx, tx, actor, "create_package", keyHash, requestHash, result.ID, ""); err != nil {
		return ServicePackage{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ServicePackage{}, err
	}
	return result, nil
}

func packageVersionHash(packageID string, versionNo int, marketCode, categoryID, serviceCode, priceVersionID string,
	amountMinor int64, currency, intervalUnit string, intervalCount int, entitlements []ServicePackageEntitlement) ([]byte, error) {
	return serviceHash(servicePackageContentHashInput{
		PackageID: packageID, VersionNo: versionNo, MarketCode: marketCode, CategoryID: categoryID,
		ServiceCode: serviceCode, PriceVersionID: priceVersionID, AmountMinor: amountMinor,
		Currency: currency, BillingIntervalUnit: intervalUnit, BillingIntervalCount: intervalCount,
		Entitlements: entitlements,
	})
}

func (s *Store) CreateServicePackageVersionDraft(ctx context.Context, actor Actor, packageID, priceVersionID, idempotencyKey,
	intervalUnit string, intervalCount int, entitlements []ServicePackageEntitlement) (ServicePackageVersion, error) {
	packageID = strings.TrimSpace(packageID)
	priceVersionID = strings.TrimSpace(priceVersionID)
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	intervalUnit = strings.TrimSpace(intervalUnit)
	if packageID == "" || priceVersionID == "" || idempotencyKey == "" || len(idempotencyKey) > 200 || validateServiceBillingInterval(intervalUnit, intervalCount) != nil {
		return ServicePackageVersion{}, ErrServicePackageInput
	}
	normalized := append([]ServicePackageEntitlement(nil), entitlements...)
	encoded, err := validateServicePackageEntitlements(normalized)
	if err != nil {
		return ServicePackageVersion{}, err
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return ServicePackageVersion{}, err
	}
	defer tx.Rollback(ctx)
	if err = authorizePlatformCatalogManagerTx(ctx, tx, actor); err != nil {
		return ServicePackageVersion{}, err
	}
	keyHash := serviceKeyHash(idempotencyKey)
	requestHash, err := serviceHash(struct { PackageID string `json:"package_id"`; PriceVersionID string `json:"price_version_id"`; IntervalUnit string `json:"interval_unit"`; IntervalCount int `json:"interval_count"`; Entitlements []ServicePackageEntitlement `json:"entitlements"` }{packageID, priceVersionID, intervalUnit, intervalCount, normalized})
	if err != nil { return ServicePackageVersion{}, err }
	if err = lockServicePackageCommandTx(ctx, tx, actor, "create_version", keyHash); err != nil { return ServicePackageVersion{}, err }
	if _, priorVersionID, found, lookupErr := findServicePackageCommandTx(ctx, tx, actor, "create_version", keyHash, requestHash); lookupErr != nil {
		return ServicePackageVersion{}, lookupErr
	} else if found {
		result, loadErr := loadServicePackageVersionTx(ctx, tx, priorVersionID, false)
		if loadErr != nil { return ServicePackageVersion{}, loadErr }
		if err = tx.Commit(ctx); err != nil { return ServicePackageVersion{}, err }
		return result, nil
	}
	var marketCode, menuID string
	err = tx.QueryRow(ctx, `
		SELECT market_code,price_menu_id FROM service_packages WHERE id=$1 FOR UPDATE
	`, packageID).Scan(&marketCode, &menuID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ServicePackageVersion{}, ErrServicePackageNotFound
	}
	if err != nil {
		return ServicePackageVersion{}, err
	}
	marketCurrency, categoryID, serviceCode, err := validatePackageMarketScopeTx(ctx, tx, marketCode, menuID)
	if err != nil {
		return ServicePackageVersion{}, err
	}
	var amountMinor int64
	var currency string
	err = tx.QueryRow(ctx, `
		SELECT amount_minor,currency FROM service_price_versions
		WHERE id=$1 AND menu_id=$2
	`, priceVersionID, menuID).Scan(&amountMinor, &currency)
	if errors.Is(err, pgx.ErrNoRows) {
		return ServicePackageVersion{}, ErrPriceUnavailable
	}
	if err != nil {
		return ServicePackageVersion{}, err
	}
	if currency != marketCurrency || ValidateAmount(amountMinor, currency) != nil {
		return ServicePackageVersion{}, ErrPriceUnavailable
	}
	var versionNo int
	if err = tx.QueryRow(ctx, `
		SELECT COALESCE(MAX(version_no),0)+1 FROM service_package_versions WHERE package_id=$1
	`, packageID).Scan(&versionNo); err != nil {
		return ServicePackageVersion{}, err
	}
	id, err := newID()
	if err != nil {
		return ServicePackageVersion{}, err
	}
	hash, err := packageVersionHash(packageID, versionNo, marketCode, categoryID, serviceCode,
		priceVersionID, amountMinor, currency, intervalUnit, intervalCount, normalized)
	if err != nil {
		return ServicePackageVersion{}, err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO service_package_versions(
			id,package_id,version_no,price_version_id,amount_minor,currency,
			billing_interval_unit,billing_interval_count,entitlements,content_sha256,status,created_by_identity_id
		) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,$10,'draft',$11)
	`, id, packageID, versionNo, priceVersionID, amountMinor, currency, intervalUnit,
		intervalCount, encoded, hash, actor.SubjectID)
	if err != nil {
		return ServicePackageVersion{}, fmt.Errorf("create package version draft: %w", err)
	}
	result, err := loadServicePackageVersionTx(ctx, tx, id, false)
	if err != nil {
		return ServicePackageVersion{}, err
	}
	if err = insertServicePackageCommandTx(ctx, tx, actor, "create_version", keyHash, requestHash, packageID, id); err != nil {
		return ServicePackageVersion{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ServicePackageVersion{}, err
	}
	return result, nil
}

func (s *Store) UpdateServicePackageVersionDraft(ctx context.Context, actor Actor, versionID, priceVersionID, idempotencyKey,
	intervalUnit string, intervalCount int, entitlements []ServicePackageEntitlement) (ServicePackageVersion, error) {
	versionID = strings.TrimSpace(versionID)
	priceVersionID = strings.TrimSpace(priceVersionID)
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	intervalUnit = strings.TrimSpace(intervalUnit)
	if versionID == "" || priceVersionID == "" || idempotencyKey == "" || len(idempotencyKey) > 200 || validateServiceBillingInterval(intervalUnit, intervalCount) != nil {
		return ServicePackageVersion{}, ErrServicePackageInput
	}
	normalized := append([]ServicePackageEntitlement(nil), entitlements...)
	encoded, err := validateServicePackageEntitlements(normalized)
	if err != nil {
		return ServicePackageVersion{}, err
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return ServicePackageVersion{}, err
	}
	defer tx.Rollback(ctx)
	if err = authorizePlatformCatalogManagerTx(ctx, tx, actor); err != nil {
		return ServicePackageVersion{}, err
	}
	keyHash := serviceKeyHash(idempotencyKey)
	requestHash, err := serviceHash(struct { VersionID string `json:"version_id"`; PriceVersionID string `json:"price_version_id"`; IntervalUnit string `json:"interval_unit"`; IntervalCount int `json:"interval_count"`; Entitlements []ServicePackageEntitlement `json:"entitlements"` }{versionID, priceVersionID, intervalUnit, intervalCount, normalized})
	if err != nil { return ServicePackageVersion{}, err }
	if err = lockServicePackageCommandTx(ctx, tx, actor, "update_version", keyHash); err != nil { return ServicePackageVersion{}, err }
	if _, priorVersionID, found, lookupErr := findServicePackageCommandTx(ctx, tx, actor, "update_version", keyHash, requestHash); lookupErr != nil {
		return ServicePackageVersion{}, lookupErr
	} else if found {
		result, loadErr := loadServicePackageVersionTx(ctx, tx, priorVersionID, false)
		if loadErr != nil { return ServicePackageVersion{}, loadErr }
		if err = tx.Commit(ctx); err != nil { return ServicePackageVersion{}, err }
		return result, nil
	}
	current, err := loadServicePackageVersionTx(ctx, tx, versionID, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return ServicePackageVersion{}, ErrServicePackageVersionNotFound
	}
	if err != nil {
		return ServicePackageVersion{}, err
	}
	if current.Status != "draft" {
		return ServicePackageVersion{}, ErrServicePackageVersionConflict
	}
	marketCurrency, categoryID, serviceCode, err := validatePackageMarketScopeTx(ctx, tx, current.MarketCode, current.PriceMenuID)
	if err != nil {
		return ServicePackageVersion{}, err
	}
	var amountMinor int64
	var currency string
	err = tx.QueryRow(ctx, `
		SELECT amount_minor,currency FROM service_price_versions
		WHERE id=$1 AND menu_id=$2
	`, priceVersionID, current.PriceMenuID).Scan(&amountMinor, &currency)
	if errors.Is(err, pgx.ErrNoRows) {
		return ServicePackageVersion{}, ErrPriceUnavailable
	}
	if err != nil {
		return ServicePackageVersion{}, err
	}
	if currency != marketCurrency || ValidateAmount(amountMinor, currency) != nil {
		return ServicePackageVersion{}, ErrPriceUnavailable
	}
	hash, err := packageVersionHash(current.PackageID, current.VersionNo, current.MarketCode, categoryID,
		serviceCode, priceVersionID, amountMinor, currency, intervalUnit, intervalCount, normalized)
	if err != nil {
		return ServicePackageVersion{}, err
	}
	_, err = tx.Exec(ctx, `
		UPDATE service_package_versions
		SET price_version_id=$2,amount_minor=$3,currency=$4,billing_interval_unit=$5,
		    billing_interval_count=$6,entitlements=$7::jsonb,content_sha256=$8
		WHERE id=$1 AND status='draft'
	`, versionID, priceVersionID, amountMinor, currency, intervalUnit, intervalCount, encoded, hash)
	if err != nil {
		return ServicePackageVersion{}, err
	}
	result, err := loadServicePackageVersionTx(ctx, tx, versionID, false)
	if err != nil {
		return ServicePackageVersion{}, err
	}
	if err = insertServicePackageCommandTx(ctx, tx, actor, "update_version", keyHash, requestHash, current.PackageID, versionID); err != nil {
		return ServicePackageVersion{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ServicePackageVersion{}, err
	}
	return result, nil
}

func loadServicePackageVersionTx(ctx context.Context, tx pgx.Tx, versionID string, lock bool) (ServicePackageVersion, error) {
	query := `
		SELECT pv.id,pv.package_id,pv.version_no,p.market_code,p.price_menu_id,m.category_id,m.service_code,
		       pv.price_version_id,pv.amount_minor,pv.currency,pv.billing_interval_unit,pv.billing_interval_count,
		       pv.entitlements,pv.content_sha256,pv.status,pv.created_at,pv.published_at
		FROM service_package_versions pv
		JOIN service_packages p ON p.id=pv.package_id
		JOIN service_price_menus m ON m.id=p.price_menu_id
		WHERE pv.id=$1
	`
	if lock {
		query += " FOR UPDATE OF pv"
	}
	var result ServicePackageVersion
	var raw, hash []byte
	err := tx.QueryRow(ctx, query, versionID).Scan(
		&result.ID, &result.PackageID, &result.VersionNo, &result.MarketCode, &result.PriceMenuID,
		&result.CategoryID, &result.ServiceCode, &result.PriceVersionID, &result.AmountMinor,
		&result.Currency, &result.BillingIntervalUnit, &result.BillingIntervalCount,
		&raw, &hash, &result.Status, &result.CreatedAt, &result.PublishedAt,
	)
	if err != nil {
		return ServicePackageVersion{}, err
	}
	if err = json.Unmarshal(raw, &result.Entitlements); err != nil {
		return ServicePackageVersion{}, err
	}
	expectedHash, err := packageVersionHash(result.PackageID, result.VersionNo, result.MarketCode, result.CategoryID, result.ServiceCode,
		result.PriceVersionID, result.AmountMinor, result.Currency, result.BillingIntervalUnit, result.BillingIntervalCount, result.Entitlements)
	if err != nil { return ServicePackageVersion{}, err }
	if !bytes.Equal(hash, expectedHash) { return ServicePackageVersion{}, ErrServicePackageSnapshotMismatch }
	result.ContentSHA256 = hex.EncodeToString(hash)
	return result, nil
}

func (s *Store) PublishServicePackageVersion(ctx context.Context, actor Actor, versionID, idempotencyKey string) (ServicePackageVersion, error) {
	versionID = strings.TrimSpace(versionID)
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	if versionID == "" || idempotencyKey == "" || len(idempotencyKey) > 200 {
		return ServicePackageVersion{}, ErrServicePackageInput
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return ServicePackageVersion{}, err
	}
	defer tx.Rollback(ctx)
	if err = authorizePlatformCatalogManagerTx(ctx, tx, actor); err != nil {
		return ServicePackageVersion{}, err
	}
	keyHash := serviceKeyHash(idempotencyKey)
	requestHash, err := serviceHash(struct { VersionID string `json:"version_id"` }{versionID})
	if err != nil { return ServicePackageVersion{}, err }
	if err = lockServicePackageCommandTx(ctx, tx, actor, "publish_version", keyHash); err != nil { return ServicePackageVersion{}, err }
	if _, priorVersionID, found, lookupErr := findServicePackageCommandTx(ctx, tx, actor, "publish_version", keyHash, requestHash); lookupErr != nil {
		return ServicePackageVersion{}, lookupErr
	} else if found {
		result, loadErr := loadServicePackageVersionTx(ctx, tx, priorVersionID, false)
		if loadErr != nil { return ServicePackageVersion{}, loadErr }
		if err = tx.Commit(ctx); err != nil { return ServicePackageVersion{}, err }
		return result, nil
	}
	version, err := loadServicePackageVersionTx(ctx, tx, versionID, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return ServicePackageVersion{}, ErrServicePackageVersionNotFound
	}
	if err != nil {
		return ServicePackageVersion{}, err
	}
	if version.Status != "draft" {
		return ServicePackageVersion{}, ErrServicePackageVersionConflict
	}
	marketCurrency, _, _, err := validatePackageMarketScopeTx(ctx, tx, version.MarketCode, version.PriceMenuID)
	if err != nil {
		return ServicePackageVersion{}, err
	}
	if err = requireCurrentPackagePriceVersionTx(ctx, tx, version.PriceMenuID, version.PriceVersionID); err != nil {
		return ServicePackageVersion{}, err
	}
	if marketCurrency != version.Currency {
		return ServicePackageVersion{}, ErrPriceUnavailable
	}
	tag, err := tx.Exec(ctx, `
		UPDATE service_package_versions
		SET status='published',published_by_identity_id=$2,published_at=now()
		WHERE id=$1 AND status='draft'
	`, versionID, actor.SubjectID)
	if err != nil {
		return ServicePackageVersion{}, err
	}
	if tag.RowsAffected() != 1 {
		return ServicePackageVersion{}, ErrServicePackageVersionConflict
	}
	result, err := loadServicePackageVersionTx(ctx, tx, versionID, false)
	if err != nil {
		return ServicePackageVersion{}, err
	}
	if err = insertServicePackageCommandTx(ctx, tx, actor, "publish_version", keyHash, requestHash, version.PackageID, versionID); err != nil {
		return ServicePackageVersion{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ServicePackageVersion{}, err
	}
	return result, nil
}

func loadServiceSubscriptionTx(ctx context.Context, tx pgx.Tx, subscriptionID, tenantID string, lock bool) (ServiceSubscription, error) {
	query := `
		SELECT s.id,s.tenant_id,s.customer_identity_id,s.package_version_id,s.state,
		       snap.package_id,snap.price_version_id,snap.amount_minor,snap.currency,
		       snap.billing_interval_unit,snap.billing_interval_count,snap.entitlements,
		       snap.snapshot_sha256,s.approval_expires_at,s.created_at,s.updated_at
		FROM service_subscriptions s
		JOIN service_subscription_snapshots snap ON snap.subscription_id=s.id
		WHERE s.id=$1 AND s.tenant_id=$2
	`
	if lock {
		query += " FOR UPDATE OF s"
	}
	var result ServiceSubscription
	var raw, hash []byte
	err := tx.QueryRow(ctx, query, subscriptionID, tenantID).Scan(
		&result.ID, &result.TenantID, &result.CustomerIdentityID, &result.PackageVersionID, &result.State,
		&result.PackageID, &result.PriceVersionID, &result.AmountMinor, &result.Currency,
		&result.BillingIntervalUnit, &result.BillingIntervalCount, &raw, &hash,
		&result.ApprovalExpiresAt, &result.CreatedAt, &result.UpdatedAt,
	)
	if err != nil {
		return ServiceSubscription{}, err
	}
	if err = json.Unmarshal(raw, &result.Entitlements); err != nil {
		return ServiceSubscription{}, err
	}
	result.SnapshotSHA256 = hex.EncodeToString(hash)
	return result, nil
}

func lockServiceSubscriptionCommandTx(ctx context.Context, tx pgx.Tx, tenantID, actorKind, actorID, commandType string, keyHash []byte) error {
	scope := tenantID + ":" + actorKind + ":" + actorID + ":" + commandType + ":" + hex.EncodeToString(keyHash)
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "service-subscription-command:"+scope)
	return err
}

func findServiceSubscriptionCommandTx(ctx context.Context, tx pgx.Tx, tenantID, actorKind, actorID, commandType string,
	keyHash, requestHash []byte) (ServiceSubscription, bool, error) {
	var storedHash []byte
	var subscriptionID, resultState string
	err := tx.QueryRow(ctx, "SELECT request_hash,subscription_id,result_state FROM service_subscription_commands WHERE tenant_id=$1 AND actor_kind=$2 AND command_type=$3 AND actor_identity_id IS NOT DISTINCT FROM NULLIF($4,'') AND idempotency_key_hash=$5 FOR SHARE", tenantID, actorKind, commandType, actorID, keyHash).Scan(&storedHash, &subscriptionID, &resultState)
	if errors.Is(err, pgx.ErrNoRows) {
		return ServiceSubscription{}, false, nil
	}
	if err != nil {
		return ServiceSubscription{}, false, err
	}
	if !bytes.Equal(storedHash, requestHash) {
		return ServiceSubscription{}, false, ErrServiceSubscriptionIdempotencyConflict
	}
	result, err := loadServiceSubscriptionTx(ctx, tx, subscriptionID, tenantID, false)
	if err != nil {
		return ServiceSubscription{}, false, err
	}
	// Replays return the command's original state, not a later subscription state.
	result.State = resultState
	return result, true, nil
}

func insertServiceSubscriptionCommandTx(ctx context.Context, tx pgx.Tx, tenantID, actorKind, actorID,
	commandType string, keyHash, requestHash []byte, subscription ServiceSubscription) (string, error) {
	id, err := newID()
	if err != nil {
		return "", err
	}
	var actor any
	if actorID != "" {
		actor = actorID
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO service_subscription_commands(
			id,tenant_id,actor_kind,actor_identity_id,command_type,idempotency_key_hash,
			request_hash,subscription_id,result_state
		) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)
	`, id, tenantID, actorKind, actor, commandType, keyHash, requestHash, subscription.ID, subscription.State)
	if err != nil {
		return "", err
	}
	return id, nil
}

func (s *Store) EnrollServicePackage(ctx context.Context, actor Actor, packageVersionID, idempotencyKey string,
	approvalExpiresAt time.Time) (ServiceSubscriptionCommandResult, error) {
	packageVersionID = strings.TrimSpace(packageVersionID)
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	if actor.Role != RoleCustomer || actor.SubjectID == "" || actor.TenantID == "" ||
		packageVersionID == "" || idempotencyKey == "" || len(idempotencyKey) > 200 ||
		!approvalExpiresAt.After(time.Now()) {
		return ServiceSubscriptionCommandResult{}, ErrServicePackageInput
	}
	approvalExpiresAt = approvalExpiresAt.UTC()
	requestHash, err := serviceHash(struct {
		Command string `json:"command"`
		PackageVersionID string `json:"package_version_id"`
		ApprovalExpiresAt time.Time `json:"approval_expires_at"`
	}{"enroll", packageVersionID, approvalExpiresAt})
	if err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	keyHash := serviceKeyHash(idempotencyKey)
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeMembershipTx(ctx, tx, actor, RoleCustomer); err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	if err = lockServiceSubscriptionCommandTx(ctx, tx, actor.TenantID, "customer", actor.SubjectID, "enroll", keyHash); err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	if replay, found, lookupErr := findServiceSubscriptionCommandTx(ctx, tx, actor.TenantID, "customer", actor.SubjectID, "enroll", keyHash, requestHash); lookupErr != nil {
		return ServiceSubscriptionCommandResult{}, lookupErr
	} else if found {
		if err = tx.Commit(ctx); err != nil {
			return ServiceSubscriptionCommandResult{}, err
		}
		return ServiceSubscriptionCommandResult{Subscription: replay, Replayed: true}, nil
	}
	version, err := loadServicePackageVersionTx(ctx, tx, packageVersionID, false)
	if errors.Is(err, pgx.ErrNoRows) {
		return ServiceSubscriptionCommandResult{}, ErrServicePackageVersionNotFound
	}
	if err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	if version.Status != "published" {
		return ServiceSubscriptionCommandResult{}, ErrPriceUnavailable
	}
	marketCurrency, _, _, err := validatePackageMarketScopeTx(ctx, tx, version.MarketCode, version.PriceMenuID)
	if err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	if err = requireCurrentPackagePriceVersionTx(ctx, tx, version.PriceMenuID, version.PriceVersionID); err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	if marketCurrency != version.Currency {
		return ServiceSubscriptionCommandResult{}, ErrPriceUnavailable
	}
	subscriptionID, err := newID()
	if err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO service_subscriptions(id,tenant_id,customer_identity_id,package_version_id,state,approval_expires_at)
		VALUES($1,$2,$3,$4,'pending_approval',$5)
	`, subscriptionID, actor.TenantID, actor.SubjectID, version.ID, approvalExpiresAt)
	if err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	snapshotID, err := newID()
	if err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	hash, err := hex.DecodeString(version.ContentSHA256)
	if err != nil || len(hash) != sha256.Size {
		return ServiceSubscriptionCommandResult{}, ErrServicePackageInput
	}
	entitlementsJSON, err := json.Marshal(version.Entitlements)
	if err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO service_subscription_snapshots(
			id,subscription_id,tenant_id,customer_identity_id,package_id,package_version_id,
			price_version_id,amount_minor,currency,billing_interval_unit,billing_interval_count,
			entitlements,snapshot_sha256
		) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12::jsonb,$13)
	`, snapshotID, subscriptionID, actor.TenantID, actor.SubjectID, version.PackageID, version.ID,
		version.PriceVersionID, version.AmountMinor, version.Currency, version.BillingIntervalUnit,
		version.BillingIntervalCount, entitlementsJSON, hash)
	if err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	result, err := loadServiceSubscriptionTx(ctx, tx, subscriptionID, actor.TenantID, false)
	if err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	if _, err = insertServiceSubscriptionCommandTx(ctx, tx, actor.TenantID, "customer", actor.SubjectID,
		"enroll", keyHash, requestHash, result); err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	return ServiceSubscriptionCommandResult{Subscription: result}, nil
}

func transitionServiceSubscription(ctx context.Context, store *Store, actor Actor, subscriptionID, commandType,
	targetState, idempotencyKey, reason, snapshotSHA256, approvalDecision string) (ServiceSubscriptionCommandResult, error) {
	subscriptionID = strings.TrimSpace(subscriptionID)
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	reason = strings.TrimSpace(reason)
	snapshotSHA256 = strings.ToLower(strings.TrimSpace(snapshotSHA256))
	if actor.Role != RoleCustomer || actor.SubjectID == "" || actor.TenantID == "" ||
		subscriptionID == "" || idempotencyKey == "" || len(idempotencyKey) > 200 || len(reason) > 500 {
		return ServiceSubscriptionCommandResult{}, ErrServicePackageInput
	}
	if (commandType == "approve" || commandType == "reject") && len(snapshotSHA256) != sha256.Size*2 {
		return ServiceSubscriptionCommandResult{}, ErrServiceSubscriptionSnapshotConflict
	}
	if commandType != "approve" && reason == "" {
		return ServiceSubscriptionCommandResult{}, ErrServicePackageInput
	}
	requestHash, err := serviceHash(struct {
		Command string `json:"command"`
		SubscriptionID string `json:"subscription_id"`
		TargetState string `json:"target_state"`
		Reason string `json:"reason"`
		SnapshotSHA256 string `json:"snapshot_sha256,omitempty"`
	}{commandType, subscriptionID, targetState, reason, snapshotSHA256})
	if err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	keyHash := serviceKeyHash(idempotencyKey)
	tx, err := store.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeMembershipTx(ctx, tx, actor, RoleCustomer); err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	if err = lockServiceSubscriptionCommandTx(ctx, tx, actor.TenantID, "customer", actor.SubjectID, commandType, keyHash); err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	if replay, found, lookupErr := findServiceSubscriptionCommandTx(ctx, tx, actor.TenantID, "customer", actor.SubjectID, commandType, keyHash, requestHash); lookupErr != nil {
		return ServiceSubscriptionCommandResult{}, lookupErr
	} else if found {
		if err = tx.Commit(ctx); err != nil {
			return ServiceSubscriptionCommandResult{}, err
		}
		return ServiceSubscriptionCommandResult{Subscription: replay, Replayed: true}, nil
	}
	current, err := loadServiceSubscriptionTx(ctx, tx, subscriptionID, actor.TenantID, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return ServiceSubscriptionCommandResult{}, ErrServiceSubscriptionNotFound
	}
	if err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	if current.CustomerIdentityID != actor.SubjectID {
		return ServiceSubscriptionCommandResult{}, ErrForbidden
	}
	if commandType == "approve" || commandType == "reject" {
		if current.State != "pending_approval" || current.SnapshotSHA256 != snapshotSHA256 {
			return ServiceSubscriptionCommandResult{}, ErrServiceSubscriptionSnapshotConflict
		}
		var databaseNow time.Time
		if err = tx.QueryRow(ctx, "SELECT now()").Scan(&databaseNow); err != nil {
			return ServiceSubscriptionCommandResult{}, err
		}
		if !databaseNow.Before(current.ApprovalExpiresAt) {
			return ServiceSubscriptionCommandResult{}, ErrServiceSubscriptionApprovalExpired
		}
	} else if commandType != "pause" && commandType != "resume" && commandType != "cancel" {
		return ServiceSubscriptionCommandResult{}, ErrServicePackageInput
	}
	allowed := (current.State == "pending_approval" && (targetState == "active" || targetState == "rejected" || targetState == "cancelled")) ||
		(current.State == "active" && (targetState == "paused" || targetState == "cancelled")) ||
		(current.State == "paused" && (targetState == "active" || targetState == "cancelled"))
	if !allowed {
		return ServiceSubscriptionCommandResult{}, ErrServiceSubscriptionStateConflict
	}
	commandID, err := insertServiceSubscriptionCommandTx(ctx, tx, actor.TenantID, "customer", actor.SubjectID,
		commandType, keyHash, requestHash, ServiceSubscription{ID: current.ID, State: targetState})
	if err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	if approvalDecision != "" {
		approvalID, idErr := newID()
		if idErr != nil {
			return ServiceSubscriptionCommandResult{}, idErr
		}
		hash, decodeErr := hex.DecodeString(current.SnapshotSHA256)
		if decodeErr != nil {
			return ServiceSubscriptionCommandResult{}, decodeErr
		}
		if _, err = tx.Exec(ctx, `
			INSERT INTO service_subscription_approvals(
				id,tenant_id,subscription_id,customer_identity_id,decision,snapshot_sha256,reason
			) VALUES($1,$2,$3,$4,$5,$6,$7)
		`, approvalID, actor.TenantID, current.ID, actor.SubjectID, approvalDecision, hash, reason); err != nil {
			return ServiceSubscriptionCommandResult{}, err
		}
	}
	transitionID, err := newID()
	if err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO service_subscription_transitions(
			id,tenant_id,subscription_id,command_id,from_state,to_state,
			actor_kind,actor_identity_id,actor_role,reason
		) VALUES($1,$2,$3,$4,$5,$6,'customer',$7,'customer',$8)
	`, transitionID, actor.TenantID, current.ID, commandID, current.State, targetState, actor.SubjectID, reason)
	if err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	_, err = tx.Exec(ctx, `
		UPDATE service_subscriptions SET state=$2,last_transition_id=$3,updated_at=now()
		WHERE id=$1 AND tenant_id=$4
	`, current.ID, targetState, transitionID, actor.TenantID)
	if err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	if targetState == "cancelled" {
		if err = growth.CancelSubscriptionOccurrencesTx(ctx, tx, actor.TenantID, current.ID); err != nil {
			return ServiceSubscriptionCommandResult{}, err
		}
	}
	result, err := loadServiceSubscriptionTx(ctx, tx, current.ID, actor.TenantID, false)
	if err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	return ServiceSubscriptionCommandResult{Subscription: result}, nil
}

func (s *Store) ApproveServiceSubscription(ctx context.Context, actor Actor, subscriptionID, snapshotSHA256, idempotencyKey string) (ServiceSubscriptionCommandResult, error) {
	return transitionServiceSubscription(ctx, s, actor, subscriptionID, "approve", "active", idempotencyKey, "", snapshotSHA256, "approved")
}

func (s *Store) RejectServiceSubscription(ctx context.Context, actor Actor, subscriptionID, snapshotSHA256, idempotencyKey, reason string) (ServiceSubscriptionCommandResult, error) {
	return transitionServiceSubscription(ctx, s, actor, subscriptionID, "reject", "rejected", idempotencyKey, reason, snapshotSHA256, "rejected")
}

func (s *Store) PauseServiceSubscription(ctx context.Context, actor Actor, subscriptionID, idempotencyKey, reason string) (ServiceSubscriptionCommandResult, error) {
	return transitionServiceSubscription(ctx, s, actor, subscriptionID, "pause", "paused", idempotencyKey, reason, "", "")
}

func (s *Store) ResumeServiceSubscription(ctx context.Context, actor Actor, subscriptionID, idempotencyKey, reason string) (ServiceSubscriptionCommandResult, error) {
	return transitionServiceSubscription(ctx, s, actor, subscriptionID, "resume", "active", idempotencyKey, reason, "", "")
}

func (s *Store) CancelServiceSubscription(ctx context.Context, actor Actor, subscriptionID, idempotencyKey, reason string) (ServiceSubscriptionCommandResult, error) {
	return transitionServiceSubscription(ctx, s, actor, subscriptionID, "cancel", "cancelled", idempotencyKey, reason, "", "")
}

func (s *Store) ExpirePendingServiceSubscription(ctx context.Context, subscriptionID string) (ServiceSubscriptionCommandResult, error) {
	subscriptionID = strings.TrimSpace(subscriptionID)
	if subscriptionID == "" {
		return ServiceSubscriptionCommandResult{}, ErrServicePackageInput
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	defer tx.Rollback(ctx)
	var tenantID, state string
	err = tx.QueryRow(ctx, `
		SELECT tenant_id,state FROM service_subscriptions WHERE id=$1 FOR UPDATE
	`, subscriptionID).Scan(&tenantID, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		return ServiceSubscriptionCommandResult{}, ErrServiceSubscriptionNotFound
	}
	if err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	if state == "expired" {
		result, loadErr := loadServiceSubscriptionTx(ctx, tx, subscriptionID, tenantID, false)
		if loadErr != nil {
			return ServiceSubscriptionCommandResult{}, loadErr
		}
		if err = tx.Commit(ctx); err != nil {
			return ServiceSubscriptionCommandResult{}, err
		}
		return ServiceSubscriptionCommandResult{Subscription: result, Replayed: true}, nil
	}
	if state != "pending_approval" {
		return ServiceSubscriptionCommandResult{}, ErrServiceSubscriptionStateConflict
	}
	var databaseNow time.Time
	if err = tx.QueryRow(ctx, "SELECT now()").Scan(&databaseNow); err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	var expiresAt time.Time
	if err = tx.QueryRow(ctx, "SELECT approval_expires_at FROM service_subscriptions WHERE id=$1", subscriptionID).Scan(&expiresAt); err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	if databaseNow.Before(expiresAt) {
		return ServiceSubscriptionCommandResult{}, ErrServiceSubscriptionApprovalNotExpired
	}
	keyHash := serviceKeyHash("system-expire:" + subscriptionID)
	requestHash, err := serviceHash(struct {
		Command string `json:"command"`
		SubscriptionID string `json:"subscription_id"`
	}{"expire", subscriptionID})
	if err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	if err = lockServiceSubscriptionCommandTx(ctx, tx, tenantID, "system", "", "expire", keyHash); err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	if replay, found, lookupErr := findServiceSubscriptionCommandTx(ctx, tx, tenantID, "system", "", "expire", keyHash, requestHash); lookupErr != nil {
		return ServiceSubscriptionCommandResult{}, lookupErr
	} else if found {
		if err = tx.Commit(ctx); err != nil {
			return ServiceSubscriptionCommandResult{}, err
		}
		return ServiceSubscriptionCommandResult{Subscription: replay, Replayed: true}, nil
	}
	current, err := loadServiceSubscriptionTx(ctx, tx, subscriptionID, tenantID, true)
	if err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	commandID, err := insertServiceSubscriptionCommandTx(ctx, tx, tenantID, "system", "", "expire",
		keyHash, requestHash, ServiceSubscription{ID: current.ID, State: "expired"})
	if err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	transitionID, err := newID()
	if err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO service_subscription_transitions(
			id,tenant_id,subscription_id,command_id,from_state,to_state,actor_kind,actor_role,reason
		) VALUES($1,$2,$3,$4,'pending_approval','expired','system','system','approval_window_elapsed')
	`, transitionID, tenantID, subscriptionID, commandID); err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	if _, err = tx.Exec(ctx, `
		UPDATE service_subscriptions SET state='expired',last_transition_id=$2,updated_at=now()
		WHERE id=$1 AND tenant_id=$3
	`, subscriptionID, transitionID, tenantID); err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	result, err := loadServiceSubscriptionTx(ctx, tx, subscriptionID, tenantID, false)
	if err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ServiceSubscriptionCommandResult{}, err
	}
	return ServiceSubscriptionCommandResult{Subscription: result}, nil
}

func (s *Store) ListActiveServiceSubscriptionEntitlements(ctx context.Context, actor Actor, subscriptionID string) ([]ServicePackageEntitlement, error) {
	subscriptionID = strings.TrimSpace(subscriptionID)
	if actor.Role != RoleCustomer || actor.SubjectID == "" || actor.TenantID == "" || subscriptionID == "" {
		return nil, ErrForbidden
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeMembershipTx(ctx, tx, actor, RoleCustomer); err != nil {
		return nil, err
	}
	subscription, err := loadServiceSubscriptionTx(ctx, tx, subscriptionID, actor.TenantID, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrServiceSubscriptionNotFound
	}
	if err != nil {
		return nil, err
	}
	if subscription.CustomerIdentityID != actor.SubjectID {
		return nil, ErrForbidden
	}
	if subscription.State != "active" {
		return nil, ErrServiceSubscriptionStateConflict
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return subscription.Entitlements, nil
}

func (s *Store) CreateServiceSubscriptionBillingIntent(ctx context.Context, actor Actor, subscriptionID, idempotencyKey string,
	periodStart, periodEnd time.Time) (ServiceSubscriptionBillingIntent, bool, error) {
	subscriptionID = strings.TrimSpace(subscriptionID)
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	if actor.Role != RoleCustomer || actor.SubjectID == "" || actor.TenantID == "" || subscriptionID == "" || idempotencyKey == "" || len(idempotencyKey) > 200 ||
		!periodEnd.After(periodStart) {
		return ServiceSubscriptionBillingIntent{}, false, ErrServicePackageInput
	}
	periodStart = periodStart.UTC()
	periodEnd = periodEnd.UTC()
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return ServiceSubscriptionBillingIntent{}, false, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeMembershipTx(ctx, tx, actor, RoleCustomer); err != nil { return ServiceSubscriptionBillingIntent{}, false, err }
	var tenantID, state, currency string
	var amountMinor int64
	err = tx.QueryRow(ctx, `
		SELECT s.tenant_id,s.state,snap.amount_minor,snap.currency
		FROM service_subscriptions s
		JOIN service_subscription_snapshots snap ON snap.subscription_id=s.id
		WHERE s.id=$1 AND s.tenant_id=$2 AND s.customer_identity_id=$3
		FOR UPDATE OF s
	`, subscriptionID, actor.TenantID, actor.SubjectID).Scan(&tenantID, &state, &amountMinor, &currency)
	if errors.Is(err, pgx.ErrNoRows) {
		return ServiceSubscriptionBillingIntent{}, false, ErrServiceSubscriptionNotFound
	}
	if err != nil {
		return ServiceSubscriptionBillingIntent{}, false, err
	}
	if state != "active" {
		return ServiceSubscriptionBillingIntent{}, false, ErrServiceSubscriptionStateConflict
	}
	keyHash := serviceKeyHash(idempotencyKey)
	requestHash, err := serviceHash(struct {
		SubscriptionID string `json:"subscription_id"`
		PeriodStart time.Time `json:"period_start"`
		PeriodEnd time.Time `json:"period_end"`
		AmountMinor int64 `json:"amount_minor"`
		Currency string `json:"currency"`
	}{subscriptionID, periodStart, periodEnd, amountMinor, currency})
	if err != nil {
		return ServiceSubscriptionBillingIntent{}, false, err
	}
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))",
		"service-subscription-billing:"+tenantID+":"+actor.SubjectID+":"+hex.EncodeToString(keyHash)); err != nil {
		return ServiceSubscriptionBillingIntent{}, false, err
	}
	var existing ServiceSubscriptionBillingIntent
	var storedHash []byte
	err = tx.QueryRow(ctx, `
		SELECT id,tenant_id,requested_by_identity_id,subscription_id,period_start,period_end,amount_minor,currency,request_hash,created_at
		FROM service_subscription_billing_intents
		WHERE tenant_id=$1 AND requested_by_identity_id=$2 AND idempotency_key_hash=$3
		FOR SHARE
	`, tenantID, actor.SubjectID, keyHash).Scan(&existing.ID, &existing.TenantID, &existing.RequestedByIdentityID, &existing.SubscriptionID,
		&existing.PeriodStart, &existing.PeriodEnd, &existing.AmountMinor, &existing.Currency, &storedHash, &existing.CreatedAt)
	if err == nil {
		if !bytes.Equal(storedHash, requestHash) {
			return ServiceSubscriptionBillingIntent{}, false, ErrServiceSubscriptionBillingIntentConflict
		}
		if err = tx.Commit(ctx); err != nil {
			return ServiceSubscriptionBillingIntent{}, false, err
		}
		return existing, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return ServiceSubscriptionBillingIntent{}, false, err
	}
	id, err := newID()
	if err != nil {
		return ServiceSubscriptionBillingIntent{}, false, err
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO service_subscription_billing_intents(
			id,tenant_id,requested_by_identity_id,subscription_id,period_start,period_end,amount_minor,currency,
			idempotency_key_hash,request_hash
		) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		RETURNING created_at
	`, id, tenantID, actor.SubjectID, subscriptionID, periodStart, periodEnd, amountMinor, currency, keyHash, requestHash).Scan(&existing.CreatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ServiceSubscriptionBillingIntent{}, false, ErrServiceSubscriptionBillingIntentConflict
		}
		return ServiceSubscriptionBillingIntent{}, false, err
	}
	existing.ID = id
	existing.TenantID = tenantID
	existing.RequestedByIdentityID = actor.SubjectID
	existing.SubscriptionID = subscriptionID
	existing.PeriodStart = periodStart
	existing.PeriodEnd = periodEnd
	existing.AmountMinor = amountMinor
	existing.Currency = currency
	if err = tx.Commit(ctx); err != nil {
		return ServiceSubscriptionBillingIntent{}, false, err
	}
	return existing, true, nil
}

func (s *Store) recordServiceSubscriptionUnknownBillingOutcome(ctx context.Context, intentID, sourceKind, reasonCode string, evidenceSHA256 []byte) (ServiceSubscriptionBillingOutcome, error) {
	intentID = strings.TrimSpace(intentID)
	reasonCode = strings.TrimSpace(reasonCode)
	if intentID == "" || (sourceKind != "offline_fake" && sourceKind != "system_reconciliation") || !serviceBillingReasonPattern.MatchString(reasonCode) ||
		(len(evidenceSHA256) != 0 && len(evidenceSHA256) != sha256.Size) {
		return ServiceSubscriptionBillingOutcome{}, ErrServicePackageInput
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return ServiceSubscriptionBillingOutcome{}, err
	}
	defer tx.Rollback(ctx)
	var tenantID string
	err = tx.QueryRow(ctx, `
		SELECT tenant_id FROM service_subscription_billing_intents WHERE id=$1 FOR UPDATE
	`, intentID).Scan(&tenantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ServiceSubscriptionBillingOutcome{}, ErrServiceSubscriptionNotFound
	}
	if err != nil {
		return ServiceSubscriptionBillingOutcome{}, err
	}
	var existing ServiceSubscriptionBillingOutcome
	var existingEvidence []byte
	err = tx.QueryRow(ctx, `
		SELECT id,intent_id,sequence_no,outcome,reason_code,source_kind,evidence_sha256,created_at
		FROM service_subscription_billing_outcomes
		WHERE intent_id=$1 ORDER BY sequence_no DESC LIMIT 1
	`, intentID).Scan(&existing.ID, &existing.IntentID, &existing.SequenceNo, &existing.Outcome,
		&existing.ReasonCode, &existing.SourceKind, &existingEvidence, &existing.CreatedAt)
	if err == nil {
		if existing.Outcome != "unknown" || existing.ReasonCode != reasonCode || existing.SourceKind != sourceKind || !bytes.Equal(existingEvidence, evidenceSHA256) {
			return ServiceSubscriptionBillingOutcome{}, ErrServiceSubscriptionBillingOutcomeConflict
		}
		if err = tx.Commit(ctx); err != nil {
			return ServiceSubscriptionBillingOutcome{}, err
		}
		return existing, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return ServiceSubscriptionBillingOutcome{}, err
	}
	id, err := newID()
	if err != nil {
		return ServiceSubscriptionBillingOutcome{}, err
	}
	var storedEvidence any
	if len(evidenceSHA256) > 0 {
		storedEvidence = evidenceSHA256
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO service_subscription_billing_outcomes(id,intent_id,sequence_no,outcome,reason_code,source_kind,evidence_sha256)
		VALUES($1,$2,1,'unknown',$3,$4,$5)
		RETURNING created_at
	`, id, intentID, reasonCode, sourceKind, storedEvidence).Scan(&existing.CreatedAt)
	if err != nil {
		return ServiceSubscriptionBillingOutcome{}, err
	}
	existing.ID = id
	existing.IntentID = intentID
	existing.SequenceNo = 1
	existing.Outcome = "unknown"
	existing.ReasonCode = reasonCode
	existing.SourceKind = sourceKind
	if err = tx.Commit(ctx); err != nil {
		return ServiceSubscriptionBillingOutcome{}, err
	}
	return existing, nil
}

type serviceSubscriptionBillingAdapter interface {
	Attempt(context.Context, ServiceSubscriptionBillingIntent) (string, error)
}

// RequestServiceSubscriptionBillingAttempt is intentionally fail-closed until
// a separately approved and explicitly enabled Finance adapter exists.
func (s *Store) requestServiceSubscriptionBillingAttempt(context.Context, string, serviceSubscriptionBillingAdapter) error {
	return ErrServiceSubscriptionBillingDisabled
}
