package marketplace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func applyMaintenanceContractTestMigrations(t *testing.T, ctx context.Context, pool *pgxpool.Pool, operatorID string) {
	t.Helper()
	applyServicePackageTestMigrations(t, ctx, pool)
	operator := Actor{SubjectID: operatorID, TenantID: platformTenantID, Role: RoleOperator}
	if err := ensureTestOperatorGrants(ctx, pool, operator, ActionCatalogManage); err != nil {
		t.Fatalf("seed catalog operator: %v", err)
	}
	for _, name := range []string{"024_organizations_properties.sql", "105_maintenance_contracts.sql"} {
		if name == "105_maintenance_contracts.sql" {
			var alreadyApplied bool
			if err := pool.QueryRow(ctx, "SELECT to_regclass('maintenance_contracts') IS NOT NULL").Scan(&alreadyApplied); err != nil {
				t.Fatalf("check maintenance contract migration state: %v", err)
			}
			if alreadyApplied { continue }
		}
		raw, readErr := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if readErr != nil { t.Fatalf("read %s: %v", name, readErr) }
		if _, err := execMigrationScript(ctx, pool, raw); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
}

func maintenanceContractTestTerms(now time.Time, marketCode string, entitlements []ServicePackageEntitlement) MaintenanceContractTerms {
	approvalRequired := false
	return MaintenanceContractTerms{
		EffectiveFrom: now.UTC().Truncate(time.Microsecond),
		ServiceScope: []MaintenanceContractServiceScope{{MarketCode: marketCode, ServiceCode: "home-cleaning", Description: "Scheduled maintenance and cleaning services"}},
		Frequency: MaintenanceContractFrequency{Unit: "month", IntervalCount: 1, VisitsPerInterval: 2},
		Entitlements: append([]ServicePackageEntitlement(nil), entitlements...),
		Limits: []MaintenanceContractLimit{},
		ApprovalRequirements: MaintenanceContractApprovalRequirements{Required: &approvalRequired, ApproverRoles: []string{}},
		PriceBasis: MaintenanceContractPriceBasis{Kind: "fixed_amount", Currency: "USD", AmountMinor: 12500},
		CancellationTerms: MaintenanceContractClause{PolicyReference: "customer-cancellation-v1", Version: "v1", Text: "Cancellation follows the expressly accepted customer policy."},
		RenewalTerms: MaintenanceContractClause{PolicyReference: "customer-renewal-v1", Version: "v1", Text: "Renewal requires the expressly accepted renewal terms."},
	}
}

func TestMaintenanceContractVersionedLifecyclePostgres(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" { t.Skip("TEST_DATABASE_URL is not configured") }
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil { t.Fatal(err) }
	defer pool.Close()
	seedID := mustNewID(t)
	operatorID := "maintenance-contract-operator-" + seedID
	applyMaintenanceContractTestMigrations(t, ctx, pool, operatorID)
	tenantID, otherTenantID := "maintenance-tenant-"+seedID[:10], "maintenance-other-tenant-"+seedID[:10]
	ids := map[string]string{
		"owner":"maintenance-owner-"+seedID,
		"admin":"maintenance-admin-"+seedID,
		"manager":"maintenance-manager-"+seedID,
		"member":"maintenance-member-"+seedID,
		"outsider":"maintenance-outsider-"+seedID,
	}
	for name, id := range ids {
		tenant := tenantID
		if name == "outsider" { tenant = otherTenantID }
		insertServicePackageTestIdentity(t, ctx, pool, id, tenant, RoleCustomer)
	}
	store := &Store{DB: pool}
	owner, admin, manager := ids["owner"], ids["admin"], ids["manager"]
	org, err := store.CreateOrganizationForIdentity(ctx, owner, tenantID, CreateOrganizationInput{
		Name:"Maintenance Contract Org", Slug:"maintenance-contract-"+seedID[:10],
	})
	if err != nil { t.Fatalf("create organization: %v", err) }
	for name, role := range map[string]string{"admin":"admin","manager":"manager","member":"member"} {
		if _, err = pool.Exec(ctx, `
			INSERT INTO organization_memberships(id,organization_id,tenant_id,identity_id,identity_role,role,status)
			VALUES($1,$2,$3,$4,'customer',$5,'active')
		`, mustNewID(t), org.ID, tenantID, ids[name], role); err != nil { t.Fatalf("add %s membership: %v", name, err) }
	}
	otherOrg, err := store.CreateOrganizationForIdentity(ctx, ids["outsider"], otherTenantID, CreateOrganizationInput{
		Name:"Other Tenant Org", Slug:"maintenance-other-"+seedID[:10],
	})
	if err != nil { t.Fatalf("create other tenant organization: %v", err) }

	marketCode := unusedServicePackageTestMarket(t, ctx, pool)
	categoryID, menuID, priceVersionID := mustNewID(t), mustNewID(t), mustNewID(t)
	if _, err = pool.Exec(ctx, `
		INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled)
		VALUES($1,'en','USD','UTC','maintenance-contract-test-v1',true)
	`, marketCode); err != nil { t.Fatalf("create market: %v", err) }
	if _, err = pool.Exec(ctx, "INSERT INTO market_locales(market_code,locale,is_default) VALUES($1,'en',true)", marketCode); err != nil { t.Fatal(err) }
	if _, err = pool.Exec(ctx, "INSERT INTO service_categories(id,slug,display_name,enabled) VALUES($1,$2,'Maintenance test category',true)", categoryID, "maintenance-"+seedID[:8]); err != nil { t.Fatal(err) }
	if _, err = pool.Exec(ctx, "INSERT INTO market_category_visibility(market_code,category_id,visible) VALUES($1,$2,true)", marketCode, categoryID); err != nil { t.Fatal(err) }
	if _, err = pool.Exec(ctx, "INSERT INTO service_price_menus(id,category_id,service_code) VALUES($1,$2,'home-cleaning')", menuID, categoryID); err != nil { t.Fatal(err) }
	if _, err = pool.Exec(ctx, "INSERT INTO service_price_versions(id,menu_id,version_no,amount_minor,currency) VALUES($1,$2,1,4500,'USD')", priceVersionID, menuID); err != nil { t.Fatal(err) }
	if _, err = pool.Exec(ctx, "UPDATE service_price_menus SET active_version_id=$2 WHERE id=$1", menuID, priceVersionID); err != nil { t.Fatal(err) }

	property1, err := store.CreatePropertyForIdentity(ctx, owner, tenantID, org.ID, CreatePropertyInput{
		Code:"MC-"+seedID[:8], Name:"Maintenance Site One", CountryCode:marketCode, RegionCode:"region-1", CityCode:"city-1", AreaCode:"area-1",
	})
	if err != nil { t.Fatalf("create first property: %v", err) }
	property2, err := store.CreatePropertyForIdentity(ctx, owner, tenantID, org.ID, CreatePropertyInput{
		Code:"MC2-"+seedID[:8], Name:"Maintenance Site Two", CountryCode:marketCode, RegionCode:"region-2", CityCode:"city-2", AreaCode:"area-2",
	})
	if err != nil { t.Fatalf("create second property: %v", err) }
	otherProperty, err := store.CreatePropertyForIdentity(ctx, ids["outsider"], otherTenantID, otherOrg.ID, CreatePropertyInput{
		Code:"OTHER-"+seedID[:8], Name:"Other Tenant Site", CountryCode:marketCode, RegionCode:"region-3", CityCode:"city-3", AreaCode:"area-3",
	})
	if err != nil { t.Fatalf("create other tenant property: %v", err) }

	entitlements := []ServicePackageEntitlement{{Code:"cleaning-visits", Quantity:2, Unit:"visit"}}
	terms := maintenanceContractTestTerms(time.Now().UTC(), marketCode, entitlements)
	input := CreateMaintenanceContractInput{ContractCode:"MC-"+seedID[:8], PropertyIDs:[]string{property1.ID}, Terms:terms}
	created, err := store.CreateMaintenanceContract(ctx, owner, tenantID, org.ID, "create-contract-001", input)
	if err != nil { t.Fatalf("create maintenance contract: %v", err) }
	if created.Replayed || created.Contract.Contract.State != "active" || created.Contract.CurrentVersion.VersionNo != 1 ||
		created.Contract.CurrentVersion.Terms.PriceBasis.AmountMinor != 12500 || len(created.Contract.CurrentVersion.Properties) != 1 {
		t.Fatalf("unexpected created contract: %#v", created)
	}
	contractID := created.Contract.Contract.ID
	version1 := created.Contract.CurrentVersion.ID
	if len(created.Contract.CurrentVersion.ContentSHA256) != 64 { t.Fatalf("invalid version content hash: %q", created.Contract.CurrentVersion.ContentSHA256) }

	replay, err := store.CreateMaintenanceContract(ctx, owner, tenantID, org.ID, "create-contract-001", input)
	if err != nil || !replay.Replayed || replay.Contract.Contract.ID != contractID {
		t.Fatalf("create idempotency replay: %#v %v", replay, err)
	}
	changedInput := input
	changedInput.ContractCode = "CHANGED-" + seedID[:8]
	if _, err = store.CreateMaintenanceContract(ctx, owner, tenantID, org.ID, "create-contract-001", changedInput); !errors.Is(err, ErrMaintenanceContractIdempotencyConflict) {
		t.Fatalf("same key with changed request must conflict: %v", err)
	}
	if _, err = store.CreateMaintenanceContract(ctx, manager, tenantID, org.ID, "manager-create-001", input); !errors.Is(err, ErrMaintenanceContractForbidden) {
		t.Fatalf("manager must not create contracts: %v", err)
	}
	if _, err = store.GetMaintenanceContractForIdentity(ctx, ids["member"], tenantID, org.ID, contractID); !errors.Is(err, ErrMaintenanceContractForbidden) {
		t.Fatalf("member must not read contract: %v", err)
	}
	managerList, err := store.ListMaintenanceContractsForIdentity(ctx, manager, tenantID, org.ID)
	if err != nil || len(managerList) != 1 || managerList[0].ID != contractID {
		t.Fatalf("manager read-only list: %#v %v", managerList, err)
	}
	if _, err = store.GetMaintenanceContractForIdentity(ctx, owner, otherTenantID, org.ID, contractID); !errors.Is(err, ErrMaintenanceContractNotFound) {
		t.Fatalf("cross-tenant contract lookup must be hidden: %v", err)
	}
	crossOrgInput := input
	crossOrgInput.ContractCode = "CROSS-" + seedID[:8]
	crossOrgInput.PropertyIDs = []string{otherProperty.ID}
	if _, err = store.CreateMaintenanceContract(ctx, owner, tenantID, org.ID, "cross-org-contract-001", crossOrgInput); !errors.Is(err, ErrMaintenanceContractNotFound) {
		t.Fatalf("cross-organization property must be hidden: %v", err)
	}

	// Property metadata changes and archival never rewrite an existing revision snapshot.
	if _, err = store.UpdatePropertyForIdentity(ctx, manager, tenantID, org.ID, property1.ID, UpdatePropertyInput{Name:stringPointer("Renamed Site One")}); err != nil {
		t.Fatalf("rename property: %v", err)
	}
	if err = store.ArchivePropertyForIdentity(ctx, owner, tenantID, org.ID, property1.ID); err != nil { t.Fatalf("archive property: %v", err) }
	archivedInput := input
	archivedInput.ContractCode = "ARCHIVED-" + seedID[:8]
	if _, err = store.CreateMaintenanceContract(ctx, owner, tenantID, org.ID, "archived-property-001", archivedInput); !errors.Is(err, ErrMaintenanceContractNotFound) {
		t.Fatalf("archived property must not enter a new contract: %v", err)
	}
	loaded, err := store.GetMaintenanceContractForIdentity(ctx, manager, tenantID, org.ID, contractID)
	if err != nil { t.Fatalf("read contract after property archival: %v", err) }
	if loaded.CurrentVersion.Properties[0].Name != "Maintenance Site One" {
		t.Fatalf("historical property snapshot changed after property edit/archive: %#v", loaded.CurrentVersion.Properties[0])
	}

	// A revision creates a new immutable version and requires approval by the explicit approver role.
	approvalRequired := true
	revisedTerms := maintenanceContractTestTerms(time.Now().UTC().Add(24*time.Hour), marketCode, entitlements)
	revisedTerms.ApprovalRequirements = MaintenanceContractApprovalRequirements{Required:&approvalRequired, ApproverRoles:[]string{"admin"}}
	revision, err := store.ReviseMaintenanceContract(ctx, owner, tenantID, org.ID, contractID, "revise-contract-001", ReviseMaintenanceContractInput{
		ExpectedVersionID:version1, PropertyIDs:[]string{property2.ID}, Terms:revisedTerms,
	})
	if err != nil { t.Fatalf("revise contract: %v", err) }
	if revision.Contract.Contract.State != "pending_approval" || revision.Contract.CurrentVersion.VersionNo != 2 {
		t.Fatalf("revision must await explicit approval: %#v", revision.Contract)
	}
	version2 := revision.Contract.CurrentVersion.ID
	if _, err = store.ReviseMaintenanceContract(ctx, owner, tenantID, org.ID, contractID, "stale-revision-001", ReviseMaintenanceContractInput{
		ExpectedVersionID:version1, PropertyIDs:[]string{property2.ID}, Terms:revisedTerms,
	}); !errors.Is(err, ErrMaintenanceContractConflict) {
		t.Fatalf("stale revision must conflict: %v", err)
	}
	if _, err = store.ApproveMaintenanceContract(ctx, owner, tenantID, org.ID, contractID, "owner-approve-001", MaintenanceContractVersionCommandInput{ExpectedVersionID:version2}); !errors.Is(err, ErrMaintenanceContractForbidden) {
		t.Fatalf("approver role list must be enforced: %v", err)
	}
	approved, err := store.ApproveMaintenanceContract(ctx, admin, tenantID, org.ID, contractID, "admin-approve-001", MaintenanceContractVersionCommandInput{ExpectedVersionID:version2})
	if err != nil || approved.Contract.Contract.State != "active" {
		t.Fatalf("admin approval: %#v %v", approved, err)
	}
	approvedReplay, err := store.ApproveMaintenanceContract(ctx, admin, tenantID, org.ID, contractID, "admin-approve-001", MaintenanceContractVersionCommandInput{ExpectedVersionID:version2})
	if err != nil || !approvedReplay.Replayed { t.Fatalf("approval idempotency replay: %#v %v", approvedReplay, err) }

	historical, err := store.GetMaintenanceContractVersionForIdentity(ctx, manager, tenantID, org.ID, contractID, version1)
	if err != nil || historical.ID != version1 || historical.Properties[0].Name != "Maintenance Site One" {
		t.Fatalf("immutable historical revision: %#v %v", historical, err)
	}
	versionHistory, err := store.ListMaintenanceContractVersionsForIdentity(ctx, manager, tenantID, org.ID, contractID)
	if err != nil || len(versionHistory) != 2 || versionHistory[0].ID != version2 || versionHistory[1].ID != version1 {
		t.Fatalf("version history listing: %#v %v", versionHistory, err)
	}
	if _, err = pool.Exec(ctx, "UPDATE maintenance_contract_versions SET service_scope='[]'::jsonb WHERE id=$1", version1); err == nil {
		t.Fatal("database must reject mutation of a contract version")
	}
	if _, err = pool.Exec(ctx, "DELETE FROM maintenance_contract_versions WHERE id=$1", version1); err == nil {
		t.Fatal("database must reject deletion of a contract version")
	}

	suspended, err := store.SuspendMaintenanceContract(ctx, admin, tenantID, org.ID, contractID, "suspend-contract-001", MaintenanceContractReasonCommandInput{
		ExpectedVersionID:version2, ReasonCode:"maintenance-pause",
	})
	if err != nil || suspended.Contract.Contract.State != "suspended" {
		t.Fatalf("suspend contract: %#v %v", suspended, err)
	}
	terminated, err := store.TerminateMaintenanceContract(ctx, owner, tenantID, org.ID, contractID, "terminate-contract-001", MaintenanceContractReasonCommandInput{
		ExpectedVersionID:version2, ReasonCode:"contract-ended",
	})
	if err != nil || terminated.Contract.Contract.State != "terminated" {
		t.Fatalf("terminate contract: %#v %v", terminated, err)
	}
	if _, err = store.SuspendMaintenanceContract(ctx, admin, tenantID, org.ID, contractID, "suspend-after-terminate", MaintenanceContractReasonCommandInput{
		ExpectedVersionID:version2, ReasonCode:"maintenance-pause",
	}); !errors.Is(err, ErrMaintenanceContractConflict) {
		t.Fatalf("terminated contract must not resume or suspend: %v", err)
	}

	// A package-based price basis snapshots the exact published package and price version.
	operator := Actor{SubjectID:operatorID, TenantID:platformTenantID, Role:RoleOperator}
	pkg, err := store.CreateServicePackage(ctx, operator, marketCode, menuID, "contract-package-create")
	if err != nil { t.Fatalf("create service package: %v", err) }
	draft, err := store.CreateServicePackageVersionDraft(ctx, operator, pkg.ID, priceVersionID, "contract-package-draft", "month", 1, entitlements)
	if err != nil { t.Fatalf("create service package version: %v", err) }
	published, err := store.PublishServicePackageVersion(ctx, operator, draft.ID, "contract-package-publish")
	if err != nil { t.Fatalf("publish service package version: %v", err) }
	packageTerms := maintenanceContractTestTerms(time.Now().UTC(), marketCode, published.Entitlements)
	packageTerms.PriceBasis = MaintenanceContractPriceBasis{Kind:"service_package_version", PackageVersionID:published.ID}
	packageInput := CreateMaintenanceContractInput{ContractCode:"PACKAGE-"+seedID[:8], PropertyIDs:[]string{property2.ID}, Terms:packageTerms}
	packageContract, err := store.CreateMaintenanceContract(ctx, owner, tenantID, org.ID, "package-contract-create", packageInput)
	if err != nil { t.Fatalf("create package-priced contract: %v", err) }
	snapshot := packageContract.Contract.CurrentVersion.Terms.PriceBasis
	if snapshot.PackageVersionID != published.ID || snapshot.PackageID != pkg.ID ||
		snapshot.PriceVersionID != priceVersionID || snapshot.PriceMenuID != menuID ||
		snapshot.AmountMinor != 4500 || snapshot.Currency != "USD" {
		t.Fatalf("contract did not snapshot immutable package price basis: %#v", snapshot)
	}

	// Two concurrent amendments against the same expected version must have exactly one winner.
	start := make(chan struct{})
	results := make(chan error, 2)
	for i := 1; i <= 2; i++ {
		i := i
		go func() {
			<-start
			concurrentTerms := maintenanceContractTestTerms(time.Now().UTC().Add(time.Duration(i)*24*time.Hour), marketCode, published.Entitlements)
			concurrentTerms.PriceBasis = MaintenanceContractPriceBasis{Kind:"service_package_version", PackageVersionID:published.ID}
			_, reviseErr := store.ReviseMaintenanceContract(ctx, owner, tenantID, org.ID, packageContract.Contract.Contract.ID,
				fmt.Sprintf("concurrent-revision-%d", i), ReviseMaintenanceContractInput{
					ExpectedVersionID:packageContract.Contract.CurrentVersion.ID,
					PropertyIDs:[]string{property2.ID}, Terms:concurrentTerms,
				})
			results <- reviseErr
		}()
	}
	close(start)
	successes, conflicts := 0, 0
	for i := 0; i < 2; i++ {
		reviseErr := <-results
		if reviseErr == nil { successes++ } else if errors.Is(reviseErr, ErrMaintenanceContractConflict) { conflicts++ } else {
			t.Fatalf("concurrent revision returned unexpected error: %v", reviseErr)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("concurrent revision lost optimistic concurrency: successes=%d conflicts=%d", successes, conflicts)
	}

	var auditCount, commandCount int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM maintenance_contract_audit_events WHERE contract_id=$1", contractID).Scan(&auditCount); err != nil { t.Fatal(err) }
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM maintenance_contract_commands WHERE contract_id=$1", contractID).Scan(&commandCount); err != nil { t.Fatal(err) }
	if auditCount != 5 || commandCount != 5 {
		t.Fatalf("contract command/audit history incomplete: audit=%d commands=%d", auditCount, commandCount)
	}
	if _, err = pool.Exec(ctx, "UPDATE identity_memberships SET status='revoked' WHERE identity_id=$1 AND tenant_id=$2 AND role='customer'", manager, tenantID); err != nil { t.Fatal(err) }
	if _, err = store.GetMaintenanceContractForIdentity(ctx, manager, tenantID, org.ID, contractID); !errors.Is(err, ErrMaintenanceContractNotFound) {
		t.Fatalf("revoked organization identity membership must immediately lose contract access: %v", err)
	}
}

func TestMaintenanceContractTermsRequireExplicitValues(t *testing.T) {
	terms := maintenanceContractTestTerms(time.Now().UTC(), "OM", []ServicePackageEntitlement{{Code:"visits",Quantity:1,Unit:"visit"}})
	terms.CancellationTerms = MaintenanceContractClause{}
	if _, err := normalizeMaintenanceContractTerms(terms); !errors.Is(err, ErrMaintenanceContractInput) {
		t.Fatalf("missing cancellation terms must fail closed: %v", err)
	}
	terms = maintenanceContractTestTerms(time.Now().UTC(), "OM", []ServicePackageEntitlement{{Code:"visits",Quantity:1,Unit:"visit"}})
	terms.ApprovalRequirements.Required = nil
	if _, err := normalizeMaintenanceContractTerms(terms); !errors.Is(err, ErrMaintenanceContractInput) {
		t.Fatalf("missing explicit approval requirement must fail closed: %v", err)
	}
	terms = maintenanceContractTestTerms(time.Now().UTC(), "OM", []ServicePackageEntitlement{{Code:"visits",Quantity:1,Unit:"visit"}})
	terms.Limits = nil
	if _, err := normalizeMaintenanceContractTerms(terms); !errors.Is(err, ErrMaintenanceContractInput) {
		t.Fatalf("missing explicit limits array must fail closed: %v", err)
	}
	terms = maintenanceContractTestTerms(time.Now().UTC(), "OM", []ServicePackageEntitlement{{Code:"visits",Quantity:1,Unit:"visit"}})
	terms.PriceBasis = MaintenanceContractPriceBasis{}
	if _, err := normalizeMaintenanceContractTerms(terms); !errors.Is(err, ErrMaintenanceContractInput) {
		t.Fatalf("missing explicit price basis must fail closed: %v", err)
	}
}
