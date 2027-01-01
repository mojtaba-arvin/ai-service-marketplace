package marketplace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/consent"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/trust/contact"
)

func newOrderContactRelayTestPool(t *testing.T) (*pgxpool.Pool, context.Context) {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		cancel()
		t.Fatalf("connect test database: %v", err)
	}
	schema := fmt.Sprintf("order_contact_relay_test_%d", time.Now().UnixNano())
	quotedSchema := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+quotedSchema); err != nil {
		admin.Close()
		cancel()
		t.Fatalf("create isolated schema: %v", err)
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		admin.Exec(context.Background(), "DROP SCHEMA "+quotedSchema+" CASCADE")
		admin.Close()
		cancel()
		t.Fatalf("parse test database config: %v", err)
	}
	if config.ConnConfig.RuntimeParams == nil {
		config.ConnConfig.RuntimeParams = make(map[string]string)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema + ",public"
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		admin.Exec(context.Background(), "DROP SCHEMA "+quotedSchema+" CASCADE")
		admin.Close()
		cancel()
		t.Fatalf("connect isolated schema: %v", err)
	}
	t.Cleanup(func() {
		pool.Close()
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cleanupCancel()
		_, _ = admin.Exec(cleanupCtx, "DROP SCHEMA "+quotedSchema+" CASCADE")
		admin.Close()
		cancel()
	})
	migrations, err := filepath.Glob(filepath.Join("..", "..", "migrations", "*.sql"))
	if err != nil {
		t.Fatalf("list migrations: %v", err)
	}
	sort.Strings(migrations)
	for _, migration := range migrations {
		script, readErr := os.ReadFile(migration)
		if readErr != nil {
			t.Fatalf("read migration %s: %v", migration, readErr)
		}
		if _, err := pool.Exec(ctx, string(script), pgx.QueryExecModeSimpleProtocol); err != nil {
			t.Fatalf("apply migration %s: %v", filepath.Base(migration), err)
		}
	}
	return pool, ctx
}

type relayPostgresFixture struct {
	consentService *consent.Service
	customerGrant  consent.Consent
	professionalGrant consent.Consent
	policy         contact.Policy
	store          *Store
}

func seedOrderContactRelayFixture(t *testing.T, pool *pgxpool.Pool, ctx context.Context) relayPostgresFixture {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Microsecond)
	customerPhone := "+96890000001"
	professionalPhone := "+96890000002"
	statements := []struct {
		query string
		args  []any
	}{
		{query: "INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled) VALUES('OM','en-OM','OMR','Asia/Muscat','market-test-v1',true)"},
		{query: "INSERT INTO market_locales(market_code,locale,is_default) VALUES('OM','en-OM',true)"},
		{query: "INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)", args: []any{"relay-customer-1", customerPhone}},
		{query: "INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)", args: []any{"relay-professional-1", professionalPhone}},
		{query: "INSERT INTO identity_memberships(id,identity_id,tenant_id,role,status) VALUES($1,$2,'relay-tenant-1','customer','active')", args: []any{"relay-membership-customer-1", "relay-customer-1"}},
		{query: "INSERT INTO identity_memberships(id,identity_id,tenant_id,role,status) VALUES($1,$2,'relay-tenant-1','professional','active')", args: []any{"relay-membership-professional-1", "relay-professional-1"}},
		{query: "INSERT INTO provider_profiles(id,identity_id,tenant_id,display_name,active,verified_at,verified_by_identity_id) VALUES('relay-provider-1','relay-professional-1','relay-tenant-1','Relay Professional',true,$1,'relay-professional-1')", args: []any{now}},
		{query: "INSERT INTO orders(id,customer_id,idempotency_key,amount_minor,currency,status,country_code,tenant_id,assigned_provider_id,internal_state) VALUES('relay-order-1','relay-customer-1','relay-order-idem-1',100,'OMR','requested','OM','relay-tenant-1','relay-provider-1','REQUESTED')"},
	}
	for _, statement := range statements {
		if _, err := pool.Exec(ctx, statement.query, statement.args...); err != nil {
			t.Fatalf("seed order contact relay fixture: %v", err)
		}
	}

	lifecycleTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin guarded order lifecycle seed: %v", err)
	}
	customerActor := Actor{TenantID: "relay-tenant-1", SubjectID: "relay-customer-1", Role: RoleCustomer}
	systemActor := Actor{TenantID: "relay-tenant-1", Role: Role("system")}
	professionalActor := Actor{TenantID: "relay-tenant-1", SubjectID: "relay-professional-1", Role: RoleProfessional}
	transitions := []struct {
		actor Actor
		from  OrderLifecycleState
		to    OrderLifecycleState
		reason string
	}{
		{customerActor, OrderLifecycleRequested, OrderLifecycleRequested, "test_initial"},
		{systemActor, OrderLifecycleRequested, OrderLifecycleMatching, "test_matching"},
		{systemActor, OrderLifecycleMatching, OrderLifecycleOffered, "test_offer"},
		{professionalActor, OrderLifecycleOffered, OrderLifecycleAccepted, "test_accept"},
	}
	for _, transition := range transitions {
		if err := recordOrderLifecycleTransitionTx(ctx, lifecycleTx, transition.actor, "relay-order-1",
			transition.from, transition.to, transition.reason); err != nil {
			_ = lifecycleTx.Rollback(ctx)
			t.Fatalf("record guarded order lifecycle transition %s -> %s: %v", transition.from, transition.to, err)
		}
	}
	if err := lifecycleTx.Commit(ctx); err != nil {
		t.Fatalf("commit guarded order lifecycle seed: %v", err)
	}

	customerScope := consent.Scope{
		TenantID: "relay-tenant-1", MarketID: "OM", Locale: "en-OM",
		Purpose: consent.PurposeOrderContactRelayCustomer,
	}
	professionalScope := consent.Scope{
		TenantID: "relay-tenant-1", MarketID: "OM", Locale: "en-OM",
		Purpose: consent.PurposeOrderContactRelayProfessional,
	}
	policy := contact.Policy{
		Version: "relay-policy-v1", RetentionPolicyVersion: "relay-retention-v1",
		CustomerConsentPolicyVersion: "customer-contact-v1",
		ProfessionalConsentPolicyVersion: "professional-contact-v1",
		CustomerConsentPurpose: consent.PurposeOrderContactRelayCustomer,
		ProfessionalConsentPurpose: consent.PurposeOrderContactRelayProfessional,
		SessionTTL: 15 * time.Minute, RetentionDuration: 24 * time.Hour,
		RateLimitCount: 10, RateLimitWindow: time.Hour, MaxActiveSessionsPerOrder: 1,
		AllowedOrderStates: []string{"ACCEPTED"},
		AllowedChannels: []contact.Channel{contact.ChannelVoice, contact.ChannelSMS, contact.ChannelEmail},
		AbuseReasonCodes: []string{"harassment"},
		RevocationReasonCodes: []string{"participant_request"},
	}
	policies := []consent.Policy{
		{
			Scope: customerScope, Version: policy.CustomerConsentPolicyVersion,
			DocumentSHA256: strings.Repeat("a", 64), Status: consent.PolicyPublished,
			Current: true, PublishedAt: now.Add(-time.Hour),
		},
		{
			Scope: professionalScope, Version: policy.ProfessionalConsentPolicyVersion,
			DocumentSHA256: strings.Repeat("b", 64), Status: consent.PolicyPublished,
			Current: true, PublishedAt: now.Add(-time.Hour),
		},
	}
	registry, err := consent.NewRegistry(policies, now)
	if err != nil {
		t.Fatalf("create consent policy registry: %v", err)
	}
	consentService := &consent.Service{
		Policies: registry, Repository: consent.NewPostgresRepository(pool),
		Now: func() time.Time { return now },
	}
	customerGrant, _, err := consentService.Grant(ctx, consent.Actor{TenantID: customerScope.TenantID, IdentityID: "relay-customer-1"}, consent.GrantCommand{
		MarketID: customerScope.MarketID, Locale: customerScope.Locale, Purpose: customerScope.Purpose,
		PolicyVersion: policy.CustomerConsentPolicyVersion, IdempotencyKey: "relay-customer-grant-1",
	})
	if err != nil {
		t.Fatalf("grant customer relay consent: %v", err)
	}
	professionalGrant, _, err := consentService.Grant(ctx, consent.Actor{TenantID: professionalScope.TenantID, IdentityID: "relay-professional-1"}, consent.GrantCommand{
		MarketID: professionalScope.MarketID, Locale: professionalScope.Locale, Purpose: professionalScope.Purpose,
		PolicyVersion: policy.ProfessionalConsentPolicyVersion, IdempotencyKey: "relay-professional-grant-1",
	})
	if err != nil {
		t.Fatalf("grant professional relay consent: %v", err)
	}
	return relayPostgresFixture{
		consentService: consentService, customerGrant: customerGrant, professionalGrant: professionalGrant, policy: policy,
		store: &Store{DB: pool, ConsentService: consentService},
	}
}

type relayPostgresProvider struct {
	beforeCreate func(context.Context, contact.ProviderRequest) error
	createCalls  int
	revokeCalls  int
}

func (p *relayPostgresProvider) CreateRelay(ctx context.Context, request contact.ProviderRequest) (contact.ProviderSession, error) {
	p.createCalls++
	if p.beforeCreate != nil {
		if err := p.beforeCreate(ctx, request); err != nil {
			return contact.ProviderSession{}, err
		}
	}
	return contact.ProviderSession{
		ID: "relay-provider-session-1", MaskedAddress: "relay-***-1234",
		ExpiresAt: request.ExpiresAt,
	}, nil
}

func (p *relayPostgresProvider) RevokeRelay(context.Context, string) error {
	p.revokeCalls++
	return nil
}

func TestOrderContactRelayPostgresConsentContactVersionAndRetention(t *testing.T) {
	pool, ctx := newOrderContactRelayTestPool(t)
	fixture := seedOrderContactRelayFixture(t, pool, ctx)
	principal := contact.Principal{TenantID: "relay-tenant-1", IdentityID: "relay-customer-1"}

	scopeResolver := &OrderContactRelayRepository{Store: fixture.store, Policy: fixture.policy}
	scope, err := scopeResolver.ResolveOrderContactScope(ctx, principal, "relay-order-1")
	if err != nil {
		t.Fatalf("resolve accepted order contact scope before relay: %v", err)
	}
	if !scope.CustomerConsentActive || !scope.ProfessionalConsentActive ||
		scope.CustomerConsentPolicyVersion != fixture.policy.CustomerConsentPolicyVersion ||
		scope.ProfessionalConsentPolicyVersion != fixture.policy.ProfessionalConsentPolicyVersion {
		t.Fatalf("resolved relay scope is missing current bilateral consent (customer_active=%t professional_active=%t customer_policy=%q professional_policy=%q)",
			scope.CustomerConsentActive, scope.ProfessionalConsentActive,
			scope.CustomerConsentPolicyVersion, scope.ProfessionalConsentPolicyVersion)
	}

	provider := &relayPostgresProvider{}
	service, err := NewOrderContactRelayService(fixture.store, fixture.policy, provider, nil)
	if err != nil {
		t.Fatalf("create relay service: %v", err)
	}
	session, replayed, err := service.Start(ctx, principal, "relay-order-1", contact.ChannelSMS, "relay-start-success-1")
	if err != nil || replayed {
		t.Fatalf("start relay = %#v replayed=%v err=%v", session, replayed, err)
	}
	if session.State != contact.SessionActive || session.MaskedAddress != "relay-***-1234" {
		t.Fatalf("unexpected active relay session: %#v", session)
	}
	var serialized string
	if err := pool.QueryRow(ctx, "SELECT to_jsonb(s)::text FROM order_contact_relay_sessions s WHERE id=$1", session.ID).Scan(&serialized); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(serialized, "+96890000001") || strings.Contains(serialized, "+96890000002") {
		t.Fatalf("raw participant contact persisted in relay session: %s", serialized)
	}
	if err := service.Revoke(ctx, principal, "relay-order-1", session.ID, "participant_request"); err != nil {
		t.Fatalf("revoke relay session: %v", err)
	}
	if provider.revokeCalls != 1 {
		t.Fatalf("provider revoke calls=%d, want 1", provider.revokeCalls)
	}
	var state string
	if err := pool.QueryRow(ctx, "SELECT state FROM order_contact_relay_sessions WHERE id=$1", session.ID).Scan(&state); err != nil || state != string(contact.SessionRevoked) {
		t.Fatalf("relay state after revoke=%q err=%v", state, err)
	}

	contactMutationProvider := &relayPostgresProvider{
		beforeCreate: func(ctx context.Context, _ contact.ProviderRequest) error {
			_, err := pool.Exec(ctx, "UPDATE phone_identities SET phone_e164=$1 WHERE id=$2", "+96890000003", "relay-professional-1")
			return err
		},
	}
	contactMutationService, err := NewOrderContactRelayService(fixture.store, fixture.policy, contactMutationProvider, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = contactMutationService.Start(ctx, principal, "relay-order-1", contact.ChannelSMS, "relay-start-contact-change-1")
	if err == nil || contactMutationProvider.revokeCalls != 1 {
		t.Fatalf("contact mutation between reserve and activate must fail and revoke provider; err=%v revokes=%d", err, contactMutationProvider.revokeCalls)
	}

	consentRevocationProvider := &relayPostgresProvider{
		beforeCreate: func(ctx context.Context, _ contact.ProviderRequest) error {
			_, _, err := fixture.consentService.Revoke(ctx,
				consent.Actor{TenantID: "relay-tenant-1", IdentityID: "relay-customer-1"},
				consent.RevokeCommand{
					MarketID: "OM", Locale: "en-OM", Purpose: consent.PurposeOrderContactRelayCustomer,
					ConsentID: fixture.customerGrant.ID, Reason: "test revocation",
					IdempotencyKey: "relay-customer-revoke-1",
				})
			return err
		},
	}
	consentRevocationService, err := NewOrderContactRelayService(fixture.store, fixture.policy, consentRevocationProvider, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = consentRevocationService.Start(ctx, principal, "relay-order-1", contact.ChannelSMS, "relay-start-consent-revoke-1")
	if err == nil || consentRevocationProvider.revokeCalls != 1 {
		t.Fatalf("consent revocation between reserve and activate must fail and revoke provider; err=%v revokes=%d", err, consentRevocationProvider.revokeCalls)
	}

	repository := &OrderContactRelayRepository{Store: fixture.store, Policy: fixture.policy}
	if _, err := repository.DeleteExpiredContactRelayData(ctx, time.Now().UTC().Add(48*time.Hour)); err != nil {
		t.Fatalf("apply relay retention cleanup: %v", err)
	}
	for _, table := range []string{"order_contact_relay_sessions", "order_contact_relay_events", "order_contact_relay_rate_limits"} {
		var count int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil || count != 0 {
			t.Fatalf("retention cleanup left %d records in %s (err=%v)", count, table, err)
		}
	}
}

func TestOrderContactRelayPostgresRequiresBothConsentPurposes(t *testing.T) {
	pool, ctx := newOrderContactRelayTestPool(t)
	fixture := seedOrderContactRelayFixture(t, pool, ctx)
	if _, _, err := fixture.consentService.Revoke(ctx,
		consent.Actor{TenantID: "relay-tenant-1", IdentityID: "relay-professional-1"},
		consent.RevokeCommand{
			MarketID: "OM", Locale: "en-OM", Purpose: consent.PurposeOrderContactRelayProfessional,
			ConsentID: fixture.professionalGrant.ID, Reason: "test revocation",
			IdempotencyKey: "relay-professional-revoke-1",
		}); err != nil {
		t.Fatalf("revoke professional relay consent: %v", err)
	}
	provider := &relayPostgresProvider{}
	service, err := NewOrderContactRelayService(fixture.store, fixture.policy, provider, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.Start(ctx, contact.Principal{TenantID: "relay-tenant-1", IdentityID: "relay-customer-1"},
		"relay-order-1", contact.ChannelSMS, "relay-start-missing-professional-consent"); err == nil {
		t.Fatal("relay must require both customer and professional consent")
	}
	if provider.createCalls != 0 {
		t.Fatalf("provider called without both consents: %d", provider.createCalls)
	}
}
