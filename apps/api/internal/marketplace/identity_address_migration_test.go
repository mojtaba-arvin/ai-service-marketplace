package marketplace

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/adapters"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketconfig"
)

func TestPostgresIdentityAddressMigrationInvariants(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := fmt.Sprintf("identity_address_%d", time.Now().UnixNano())
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") }()

	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.MaxConns = 8
	if config.ConnConfig.RuntimeParams == nil {
		config.ConnConfig.RuntimeParams = map[string]string{}
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema + ",public"
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	migrations := []string{
		"001_walking_skeleton.sql",
		"002_identity.sql",
		"003_sessions.sql",
		"004_catalog.sql",
		"006_provider_eligibility.sql",
		"007_market_config.sql",
		"015_order_schedule.sql",
		"018_dispatch_offers.sql",
		"022_identity_memberships.sql",
		"023_order_tenant_scope.sql",
		"025_auth_devices.sql",
		"064_identity_address_book.sql",
		"077_identity_saved_address_commands.sql",
	"096_order_lifecycle_state_machine.sql",}
	for _, name := range migrations {
		script, readErr := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if _, err = execMigrationScript(ctx, pool, script); err != nil {
			t.Fatalf("migration %s: %v", name, err)
		}
	}
	// The production membership lifecycle migration adds this state column;
	// this focused migration test uses the minimal membership table foundation.
	if _, err = pool.Exec(ctx, `ALTER TABLE identity_memberships ADD COLUMN status text NOT NULL DEFAULT 'active'`); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled) VALUES('OM','en-US','OMR','Asia/Muscat','identity-test-v1',true)`,
		`INSERT INTO market_locales(market_code,locale,is_default) VALUES('OM','en-US',true),('OM','ar-OM',false)`,
		`INSERT INTO phone_identities(id,phone_e164) VALUES('identity-1','+96890000001'),('identity-2','+96890000002'),('professional-1','+96890000003'),('professional-2','+96890000004'),
			 ('support-1','+96890000005'),('operator-1','+96890000006')`,
		`INSERT INTO identity_memberships(id,identity_id,tenant_id,role,status) VALUES
		 ('membership-customer-1','identity-1','tenant-1','customer','active'),
		 ('membership-customer-2','identity-2','tenant-2','customer','active'),
		 ('membership-professional-1','professional-1','tenant-1','professional','active'),
		 ('membership-professional-2','professional-2','tenant-1','professional','active'),
			 ('membership-support-1','support-1','tenant-1','support','active'),
			 ('membership-operator-1','operator-1','tenant-1','operator','active')`,
		`INSERT INTO provider_profiles(id,identity_id,tenant_id,display_name) VALUES
		 ('provider-1','professional-1','tenant-1','Assigned professional'),
		 ('provider-2','professional-2','tenant-1','Unassigned professional')`,
		`INSERT INTO customer_addresses(id,identity_id,tenant_id,market_code,locale,label,address_line1,locality,country_code,formatted_address,is_default)
		 VALUES('address-1','identity-1','tenant-1','OM','en-US','Home','1 Example Street','Muscat','OM','1 Example Street, Muscat, OM',true)`,
	} {
		if _, err = pool.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}

	if _, err = pool.Exec(ctx, `INSERT INTO customer_addresses(id,identity_id,tenant_id,market_code,locale,label,address_line1,locality,country_code,formatted_address,is_default)
		VALUES('address-default-conflict','identity-1','tenant-1','OM','ar-OM','Home','2 Example Street','Muscat','OM','2 Example Street, Muscat, OM',true)`); err == nil {
		t.Fatal("a second default in another locale of the same market was accepted")
	}

	if _, err = pool.Exec(ctx, `INSERT INTO external_identity_links("provider",provider_subject,phone_identity_id)
		VALUES('google','provider-subject-1','identity-1')`); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO external_identity_links("provider",provider_subject,phone_identity_id)
		VALUES('google','provider-subject-1','identity-2')`); err == nil {
		t.Fatal("duplicate provider-subject link was accepted")
	}
	digest := sha256.Sum256([]byte("one-time-login-nonce"))
	if _, err = pool.Exec(ctx, `INSERT INTO external_identity_link_nonces(identity_id,"provider",nonce_hash,expires_at)
		VALUES(NULL,'google',$1,now()+interval '5 minutes')`, digest[:]); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO external_identity_link_nonces(identity_id,"provider",nonce_hash,expires_at)
		VALUES(NULL,'google',$1,now()+interval '5 minutes')`, digest[:]); err == nil {
		t.Fatal("duplicate provider-scoped nonce digest was accepted")
	}


	if _, err = pool.Exec(ctx, `INSERT INTO orders(id,customer_id,idempotency_key,amount_minor,currency,status,
		scheduled_at,country_code,region_code,city_code,area_code,tenant_id,assigned_provider_id,
		saved_address_id,order_address_snapshot,order_address_snapshot_at)
		SELECT 'order-1','identity-1','order-key-1',1000,'OMR','requested',now()+interval '1 day',
			'OM','muscat','muscat','area-1','tenant-1','provider-1',a.id,
			(SELECT jsonb_build_object('id',a.id,'label',a.label,'address_line1',a.address_line1,'address_line2',a.address_line2,
			 'locality',a.locality,'region',a.region,'postal_code',a.postal_code,'country_code',a.country_code,
			 'formatted_address',a.formatted_address,'latitude',a.latitude,'longitude',a.longitude)),
			now()
		FROM customer_addresses a WHERE a.id='address-1'`); err != nil {
		t.Fatalf("insert immutable address snapshot: %v", err)
	}
	store := &Store{DB: pool}
	registry, err := marketconfig.New([]marketconfig.Config{
		{MarketID: "OM", Locale: "en-US", Currency: "OMR", TimeZone: "Asia/Muscat", PolicyVersion: "identity-test-v1"},
		{MarketID: "OM", Locale: "ar-OM", Currency: "OMR", TimeZone: "Asia/Muscat", PolicyVersion: "identity-test-v1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	actor := Actor{SubjectID: "identity-1", TenantID: "tenant-1", Role: RoleCustomer}
	matrix, err := marketconfig.NewMatrix(registry, []marketconfig.AdapterConfig{
		{MarketID: "OM", Locale: "en-US", PolicyVersion: "identity-test-v1", Adapter: "identity.google", Capabilities: []string{"link", "login"}},
		{MarketID: "OM", Locale: "ar-OM", PolicyVersion: "identity-test-v1", Adapter: "identity.google", Capabilities: []string{"link", "login"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	linkNonceOne, err := store.CreateIdentityNonce(ctx, "identity-1", adapters.ProviderGoogle, 5*time.Minute)
	if err != nil { t.Fatal(err) }
	linkNonceTwo, err := store.CreateIdentityNonce(ctx, "identity-2", adapters.ProviderGoogle, 5*time.Minute)
	if err != nil { t.Fatal(err) }
	now := time.Now().UTC()
	assertionOne := adapters.VerifiedExternalIdentity{Provider: adapters.ProviderGoogle, Subject: "provider-subject-race", Nonce: linkNonceOne, IssuedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Minute)}
	assertionTwo := adapters.VerifiedExternalIdentity{Provider: adapters.ProviderGoogle, Subject: "provider-subject-race", Nonce: linkNonceTwo, IssuedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Minute)}
	actorTwo := Actor{SubjectID: "identity-2", TenantID: "tenant-2", Role: RoleCustomer}
	startLinks := make(chan struct{})
	linkResults := make(chan error, 2)
	var linkWG sync.WaitGroup
	for _, candidate := range []struct{ actor Actor; assertion adapters.VerifiedExternalIdentity }{{actor, assertionOne}, {actorTwo, assertionTwo}} {
		linkWG.Add(1)
		go func(candidate struct{ actor Actor; assertion adapters.VerifiedExternalIdentity }) {
			defer linkWG.Done()
			<-startLinks
			linkResults <- store.LinkExternalIdentity(ctx, candidate.actor, matrix, "OM", "en-US", staticExternalIdentityVerifier{identity: candidate.assertion}, PostgresIdentityNonceStore{}, "opaque-assertion")
		}(candidate)
	}
	close(startLinks)
	linkWG.Wait()
	close(linkResults)
	linkSuccesses, linkConflicts := 0, 0
	for linkErr := range linkResults {
		switch {
		case linkErr == nil:
			linkSuccesses++
		case errors.Is(linkErr, ErrExternalIdentityLinkedElsewhere):
			linkConflicts++
		default:
			t.Fatalf("unexpected concurrent provider-link result: %v", linkErr)
		}
	}
	if linkSuccesses != 1 || linkConflicts != 1 {
		t.Fatalf("concurrent provider linking: successes=%d conflicts=%d, want 1 each", linkSuccesses, linkConflicts)
	}
	var raceLinkCount int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM external_identity_links WHERE "provider"='google' AND provider_subject='provider-subject-race'`).Scan(&raceLinkCount); err != nil {
		t.Fatal(err)
	}
	if raceLinkCount != 1 {
		t.Fatalf("concurrent provider-link rows = %d, want 1", raceLinkCount)
	}

	consumeNonce, err := store.CreateIdentityNonce(ctx, "identity-1", adapters.ProviderGoogle, 5*time.Minute)
	if err != nil { t.Fatal(err) }
	consumeStart := make(chan struct{})
	consumeResults := make(chan error, 2)
	var consumeWG sync.WaitGroup
	for range 2 {
		consumeWG.Add(1)
		go func() {
			defer consumeWG.Done()
			<-consumeStart
			tx, beginErr := pool.Begin(ctx)
			if beginErr != nil { consumeResults <- beginErr; return }
			defer tx.Rollback(ctx)
			consumeErr := (PostgresIdentityNonceStore{}).Consume(ctx, tx, "identity-1", string(adapters.ProviderGoogle), consumeNonce, time.Now().Add(5*time.Minute))
			if consumeErr != nil { consumeResults <- consumeErr; return }
			consumeResults <- tx.Commit(ctx)
		}()
	}
	close(consumeStart)
	consumeWG.Wait()
	close(consumeResults)
	consumeSuccesses, consumeReplays := 0, 0
	for consumeErr := range consumeResults {
		switch {
		case consumeErr == nil:
			consumeSuccesses++
		case errors.Is(consumeErr, ErrIdentityNonceReplay):
			consumeReplays++
		default:
			t.Fatalf("unexpected concurrent nonce-consumption result: %v", consumeErr)
		}
	}
	if consumeSuccesses != 1 || consumeReplays != 1 {
		t.Fatalf("concurrent nonce consumption: successes=%d replays=%d, want 1 each", consumeSuccesses, consumeReplays)
	}
	if _, err = store.CreateSavedAddress(ctx, actor, registry, "OM", "ar-OM", SavedAddressInput{
		Label: "Invalid country", AddressLine1: "2 Example Street", Locality: "Muscat", CountryCode: "AE",
	}, nil); !errors.Is(err, ErrInvalidAddress) {
		t.Fatalf("cross-market address was accepted: %v", err)
	}
	address, err := store.CreateSavedAddress(ctx, actor, registry, "OM", "ar-OM", SavedAddressInput{
		Label: "Work", AddressLine1: "2 Example Street", Locality: "Muscat", CountryCode: "OM",
	}, nil)
	if err != nil {
		t.Fatalf("create second-locale address: %v", err)
	}
	if err = store.SetDefaultSavedAddress(ctx, actor, registry, "OM", "ar-OM", address.ID); err != nil {
		t.Fatalf("set cross-locale market default: %v", err)
	}
	var defaultCount int
	var defaultID string
	if err = pool.QueryRow(ctx, `SELECT count(*),min(id) FROM customer_addresses WHERE identity_id='identity-1' AND tenant_id='tenant-1' AND market_code='OM' AND is_default=true`).Scan(&defaultCount, &defaultID); err != nil {
		t.Fatal(err)
	}
	if defaultCount != 1 || defaultID != address.ID {
		t.Fatalf("market default = %s (%d rows), want %s (1 row)", defaultID, defaultCount, address.ID)
	}
	concurrentAddress, err := store.CreateSavedAddress(ctx, actor, registry, "OM", "en-US", SavedAddressInput{
		Label: "Other", AddressLine1: "3 Example Street", Locality: "Muscat", CountryCode: "OM",
	}, nil)
	if err != nil {
		t.Fatalf("create concurrent default candidate: %v", err)
	}
	startDefaults := make(chan struct{})
	defaultErrors := make(chan error, 2)
	var defaultWG sync.WaitGroup
	for _, candidate := range []struct{ locale, id string }{{"ar-OM", address.ID}, {"en-US", concurrentAddress.ID}} {
		defaultWG.Add(1)
		go func(locale, id string) {
			defer defaultWG.Done()
			<-startDefaults
			defaultErrors <- store.SetDefaultSavedAddress(ctx, actor, registry, "OM", locale, id)
		}(candidate.locale, candidate.id)
	}
	close(startDefaults)
	defaultWG.Wait()
	close(defaultErrors)
	for defaultErr := range defaultErrors {
		if defaultErr != nil {
			t.Fatalf("concurrent default selection failed: %v", defaultErr)
		}
	}
	if err = pool.QueryRow(ctx, `SELECT count(*),min(id) FROM customer_addresses WHERE identity_id='identity-1' AND tenant_id='tenant-1' AND market_code='OM' AND is_default=true`).Scan(&defaultCount, &defaultID); err != nil {
		t.Fatal(err)
	}
	if defaultCount != 1 || (defaultID != address.ID && defaultID != concurrentAddress.ID) {
		t.Fatalf("concurrent market default = %s (%d rows), want exactly one selected candidate", defaultID, defaultCount)
	}
	customerSnapshot, err := store.GetOrderAddressSnapshot(ctx, Actor{SubjectID: "identity-1", TenantID: "tenant-1", Role: RoleCustomer}, "order-1")
	if err != nil || len(customerSnapshot) == 0 {
		t.Fatalf("owning customer could not retrieve order snapshot: %s %v", customerSnapshot, err)
	}
	if !strings.Contains(string(customerSnapshot), "1 Example Street") || strings.Contains(string(customerSnapshot), "2 Example Street") {
		t.Fatalf("order snapshot changed after the address-book default changed: %s", customerSnapshot)
	}
	professionalSnapshot, err := store.GetOrderAddressSnapshot(ctx, Actor{SubjectID: "professional-1", TenantID: "tenant-1", Role: RoleProfessional}, "order-1")
	if err != nil || len(professionalSnapshot) == 0 {
		t.Fatalf("currently assigned professional could not retrieve order snapshot: %s %v", professionalSnapshot, err)
	}
	if _, err = store.GetOrderAddressSnapshot(ctx, Actor{SubjectID: "professional-2", TenantID: "tenant-1", Role: RoleProfessional}, "order-1"); !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("unassigned professional received an order address: %v", err)
	}
	if _, err = store.GetOrderAddressSnapshot(ctx, Actor{SubjectID: "identity-2", TenantID: "tenant-2", Role: RoleCustomer}, "order-1"); !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("unrelated tenant received an order address: %v", err)
	}

	if _, err = pool.Exec(ctx, `UPDATE orders SET order_address_snapshot='{"address_line1":"tampered"}'::jsonb WHERE id='order-1'`); err == nil {
		t.Fatal("immutable order address snapshot was modified")
	}
	if _, err = pool.Exec(ctx, `UPDATE orders SET updated_at=now() WHERE id='order-1'`); err != nil {
		t.Fatalf("unrelated order metadata update was blocked: %v", err)
	}
	if err = store.DeleteSavedAddress(ctx, actor, registry, "OM", "en-US", "address-1"); !errors.Is(err, ErrAddressReferenced) {
		t.Fatalf("saved address referenced by an order was not protected: %v", err)
	}
	pepper := []byte(strings.Repeat("session-test-pepper-", 2))
	issueAccessToken := func(phone string) string {
		tokens, issueErr := store.IssueSession(ctx, VerifiedIdentity{phone: phone}, pepper, 15*time.Minute, time.Hour)
		if issueErr != nil {
			t.Fatalf("issue test session for %s: %v", phone, issueErr)
		}
		return tokens.AccessToken
	}
	customerToken := issueAccessToken("+96890000001")
	assignedProfessionalToken := issueAccessToken("+96890000003")
	unassignedProfessionalToken := issueAccessToken("+96890000004")
	supportToken := issueAccessToken("+96890000005")
	operatorToken := issueAccessToken("+96890000006")
	handler := &Handler{
		Store: store, DefaultTenantID: "tenant-1", SessionPepper: pepper,
		IdentityVerifiers: map[adapters.IdentityProvider]adapters.IdentityTokenVerifier{
			adapters.ProviderGoogle: staticExternalIdentityVerifier{identity: adapters.VerifiedExternalIdentity{Provider: adapters.ProviderGoogle}},
		},
		IdentityMarketMatrix: matrix,
	}
	doHTTP := func(method, path, body, token string, idempotencyKey ...string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" { request.Header.Set("Authorization", "Bearer "+token) }
		if len(idempotencyKey) > 0 && idempotencyKey[0] != "" { request.Header.Set("Idempotency-Key", idempotencyKey[0]) }
		if body != "" { request.Header.Set("Content-Type", "application/json") }
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}

	addressInput := SavedAddressInput{Label: "HTTP home", AddressLine1: "10 HTTP Street", Locality: "Muscat", CountryCode: "OM"}
	addressJSON, err := json.Marshal(addressInput)
	if err != nil { t.Fatal(err) }
	addressPath := "/v1/customer/addresses?market_code=OM&locale=en-US"
	missingKeyResponse := doHTTP(http.MethodPost, addressPath, string(addressJSON), customerToken)
	if missingKeyResponse.Code != http.StatusBadRequest {
		t.Fatalf("HTTP address create without idempotency key status=%d body=%s", missingKeyResponse.Code, missingKeyResponse.Body.String())
	}
	createdResponse := doHTTP(http.MethodPost, addressPath, string(addressJSON), customerToken, "http-create-key")
	if createdResponse.Code != http.StatusCreated {
		t.Fatalf("HTTP address create status=%d body=%s", createdResponse.Code, createdResponse.Body.String())
	}
	var createdPayload struct { Address SavedAddress `json:"address"` }
	if err = json.Unmarshal(createdResponse.Body.Bytes(), &createdPayload); err != nil || createdPayload.Address.ID == "" {
		t.Fatalf("decode HTTP address create response: address=%#v err=%v", createdPayload.Address, err)
	}
	createReplay := doHTTP(http.MethodPost, addressPath, string(addressJSON), customerToken, "http-create-key")
	if createReplay.Code != http.StatusOK || !strings.Contains(createReplay.Body.String(), createdPayload.Address.ID) || strings.Contains(createReplay.Body.String(), "HTTP Street") {
		t.Fatalf("HTTP create replay must return only the receipt: status=%d body=%s", createReplay.Code, createReplay.Body.String())
	}
	listResponse := doHTTP(http.MethodGet, addressPath, "", customerToken)
	if listResponse.Code != http.StatusOK || !strings.Contains(listResponse.Body.String(), createdPayload.Address.ID) {
		t.Fatalf("HTTP address list status=%d body=%s", listResponse.Code, listResponse.Body.String())
	}
	updatedInput := SavedAddressInput{Label: "HTTP work", AddressLine1: "11 HTTP Street", Locality: "Muscat", CountryCode: "OM"}
	updatedJSON, err := json.Marshal(updatedInput)
	if err != nil { t.Fatal(err) }
	itemPath := "/v1/customer/addresses/" + createdPayload.Address.ID + "?market_code=OM&locale=en-US"
	updatedResponse := doHTTP(http.MethodPut, itemPath, string(updatedJSON), customerToken, "http-update-key")
	if updatedResponse.Code != http.StatusOK || !strings.Contains(updatedResponse.Body.String(), "11 HTTP Street") {
		t.Fatalf("HTTP address update status=%d body=%s", updatedResponse.Code, updatedResponse.Body.String())
	}
	updateReplay := doHTTP(http.MethodPut, itemPath, string(updatedJSON), customerToken, "http-update-key")
	if updateReplay.Code != http.StatusOK || !strings.Contains(updateReplay.Body.String(), createdPayload.Address.ID) || strings.Contains(updateReplay.Body.String(), "11 HTTP Street") {
		t.Fatalf("HTTP update replay must return only the receipt: status=%d body=%s", updateReplay.Code, updateReplay.Body.String())
	}
	defaultPath := "/v1/customer/addresses/"+createdPayload.Address.ID+"/default?market_code=OM&locale=en-US"
	defaultResponse := doHTTP(http.MethodPost, defaultPath, "{}", customerToken, "http-default-key")
	if defaultResponse.Code != http.StatusOK {
		t.Fatalf("HTTP default address status=%d body=%s", defaultResponse.Code, defaultResponse.Body.String())
	}
	var defaultPayload struct { IsDefault bool `json:"is_default"` }
	if err = json.Unmarshal(defaultResponse.Body.Bytes(), &defaultPayload); err != nil || !defaultPayload.IsDefault {
		t.Fatalf("decode HTTP default response: %#v err=%v", defaultPayload, err)
	}
	defaultReplay := doHTTP(http.MethodPost, defaultPath, "{}", customerToken, "http-default-key")
	if defaultReplay.Code != http.StatusOK || !strings.Contains(defaultReplay.Body.String(), createdPayload.Address.ID) || strings.Contains(defaultReplay.Body.String(), "is_default") {
		t.Fatalf("HTTP default replay must return only the receipt: status=%d body=%s", defaultReplay.Code, defaultReplay.Body.String())
	}
	listResponse = doHTTP(http.MethodGet, addressPath, "", customerToken)
	var listedPayload struct { Addresses []SavedAddress `json:"addresses"` }
	if err = json.Unmarshal(listResponse.Body.Bytes(), &listedPayload); err != nil {
		t.Fatalf("decode HTTP address list: %v", err)
	}
	foundDefault := false
	for _, item := range listedPayload.Addresses {
		if item.ID == createdPayload.Address.ID && item.IsDefault { foundDefault = true }
	}
	if !foundDefault { t.Fatal("HTTP address default selection was not persisted") }
	deleteResponse := doHTTP(http.MethodDelete, itemPath, "", customerToken, "http-delete-key")
	if deleteResponse.Code != http.StatusNoContent {
		t.Fatalf("HTTP address delete status=%d body=%s", deleteResponse.Code, deleteResponse.Body.String())
	}
	deleteReplay := doHTTP(http.MethodDelete, itemPath, "", customerToken, "http-delete-key")
	if deleteReplay.Code != http.StatusOK || !strings.Contains(deleteReplay.Body.String(), createdPayload.Address.ID) {
		t.Fatalf("HTTP delete replay receipt: status=%d body=%s", deleteReplay.Code, deleteReplay.Body.String())
	}

	linkNonceBody, _ := json.Marshal(map[string]string{"provider":"google","purpose":"link","market_code":"OM","locale":"en-US"})
	linkNonceResponse := doHTTP(http.MethodPost, "/v1/auth/identity-links/nonce", string(linkNonceBody), customerToken)
	if linkNonceResponse.Code != http.StatusCreated {
		t.Fatalf("HTTP link nonce status=%d body=%s", linkNonceResponse.Code, linkNonceResponse.Body.String())
	}
	var linkNoncePayload struct {
		Nonce string `json:"nonce"`
		ExpiresInSeconds int `json:"expires_in_seconds"`
	}
	if err = json.Unmarshal(linkNonceResponse.Body.Bytes(), &linkNoncePayload); err != nil || linkNoncePayload.Nonce == "" || linkNoncePayload.ExpiresInSeconds <= 0 {
		t.Fatalf("decode HTTP link nonce: nonce=%q err=%v", linkNoncePayload.Nonce, err)
	}
	now = time.Now().UTC()
	handler.IdentityVerifiers[adapters.ProviderGoogle] = staticExternalIdentityVerifier{identity: adapters.VerifiedExternalIdentity{
		Provider: adapters.ProviderGoogle, Subject: "http-linked-provider-subject", Nonce: linkNoncePayload.Nonce,
		IssuedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Minute),
	}}
	linkBody, _ := json.Marshal(map[string]string{"provider":"google","market_code":"OM","locale":"en-US","token":"opaque-provider-assertion"})
	linkResponse := doHTTP(http.MethodPost, "/v1/auth/identity-links", string(linkBody), customerToken)
	if linkResponse.Code != http.StatusCreated {
		t.Fatalf("HTTP identity link status=%d body=%s", linkResponse.Code, linkResponse.Body.String())
	}
	var linkPayload struct { Linked bool `json:"linked"` }
	if err = json.Unmarshal(linkResponse.Body.Bytes(), &linkPayload); err != nil || !linkPayload.Linked {
		t.Fatalf("decode HTTP identity-link response: %#v err=%v", linkPayload, err)
	}

	loginNonceBody, _ := json.Marshal(map[string]string{"provider":"google","purpose":"login","market_code":"OM","locale":"en-US"})
	loginNonceResponse := doHTTP(http.MethodPost, "/v1/auth/identity-links/nonce", string(loginNonceBody), "")
	if loginNonceResponse.Code != http.StatusCreated {
		t.Fatalf("HTTP login nonce status=%d body=%s", loginNonceResponse.Code, loginNonceResponse.Body.String())
	}
	var loginNoncePayload struct { Nonce string `json:"nonce"` }
	if err = json.Unmarshal(loginNonceResponse.Body.Bytes(), &loginNoncePayload); err != nil || loginNoncePayload.Nonce == "" {
		t.Fatalf("decode HTTP login nonce: nonce=%q err=%v", loginNoncePayload.Nonce, err)
	}
	now = time.Now().UTC()
	handler.IdentityVerifiers[adapters.ProviderGoogle] = staticExternalIdentityVerifier{identity: adapters.VerifiedExternalIdentity{
		Provider: adapters.ProviderGoogle, Subject: "http-linked-provider-subject", Nonce: loginNoncePayload.Nonce,
		IssuedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Minute),
	}}
	loginResponse := doHTTP(http.MethodPost, "/v1/auth/identity-links/login", string(linkBody), "")
	if loginResponse.Code != http.StatusOK {
		t.Fatalf("HTTP provider login status=%d body=%s", loginResponse.Code, loginResponse.Body.String())
	}
	var loginTokens SessionTokens
	if err = json.Unmarshal(loginResponse.Body.Bytes(), &loginTokens); err != nil || loginTokens.AccessToken == "" {
		t.Fatalf("decode HTTP provider login session: token=%q err=%v", loginTokens.AccessToken, err)
	}
	loginPrincipal, err := store.AuthenticateAccessToken(ctx, loginTokens.AccessToken, pepper)
	if err != nil || loginPrincipal.IdentityID != "identity-1" {
		t.Fatalf("provider login resolved identity=%q err=%v, want identity-1", loginPrincipal.IdentityID, err)
	}

	linkOnlyMatrix, err := marketconfig.NewMatrix(registry, []marketconfig.AdapterConfig{{
		MarketID: "OM", Locale: "en-US", PolicyVersion: "identity-test-v1",
		Adapter: "identity.google", Capabilities: []string{"link"},
	}})
	if err != nil { t.Fatal(err) }
	handler.IdentityMarketMatrix = linkOnlyMatrix
	missingLoginCapability := doHTTP(http.MethodPost, "/v1/auth/identity-links/nonce", string(loginNonceBody), "")
	if missingLoginCapability.Code != http.StatusServiceUnavailable {
		t.Fatalf("provider login nonce without market login capability returned %d: %s", missingLoginCapability.Code, missingLoginCapability.Body.String())
	}
	handler.IdentityMarketMatrix = matrix

	customerAddressResponse := doHTTP(http.MethodGet, "/v1/orders/order-1/address", "", customerToken)
	if customerAddressResponse.Code != http.StatusOK || !strings.Contains(customerAddressResponse.Body.String(), "1 Example Street") {
		t.Fatalf("owning customer HTTP order-address status=%d body=%s", customerAddressResponse.Code, customerAddressResponse.Body.String())
	}
	var customerOrderAddress struct { Address map[string]any `json:"address"` }
	if err = json.Unmarshal(customerAddressResponse.Body.Bytes(), &customerOrderAddress); err != nil || customerOrderAddress.Address["address_line1"] != "1 Example Street" {
		t.Fatalf("decode owning customer order-address response: %#v err=%v", customerOrderAddress, err)
	}
	assignedAddressResponse := doHTTP(http.MethodGet, "/v1/professional/orders/order-1/address", "", assignedProfessionalToken)
	if assignedAddressResponse.Code != http.StatusOK || !strings.Contains(assignedAddressResponse.Body.String(), "1 Example Street") {
		t.Fatalf("assigned professional HTTP order-address status=%d body=%s", assignedAddressResponse.Code, assignedAddressResponse.Body.String())
	}
	unassignedAddressResponse := doHTTP(http.MethodGet, "/v1/professional/orders/order-1/address", "", unassignedProfessionalToken)
	if unassignedAddressResponse.Code != http.StatusNotFound {
		t.Fatalf("unassigned professional HTTP order-address status=%d body=%s", unassignedAddressResponse.Code, unassignedAddressResponse.Body.String())
	}
	for _, denied := range []struct{ role, token, path string }{
		{"support", supportToken, "/v1/orders/order-1/address"},
		{"operator", operatorToken, "/v1/professional/orders/order-1/address"},
	} {
		response := doHTTP(http.MethodGet, denied.path, "", denied.token)
		if response.Code != http.StatusForbidden {
			t.Fatalf("%s HTTP order-address access returned %d: %s", denied.role, response.Code, response.Body.String())
		}
	}

	openapiBytes, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "packages", "contracts", "openapi.v1.json"))
	if err != nil {
		t.Fatalf("read OpenAPI contract: %v", err)
	}
	assertIdentityAddressOpenAPIContract(t, openapiBytes)

}

type identityAddressOpenAPISpec struct {
	Paths map[string]map[string]identityAddressOpenAPIOperation `json:"paths"`
	Components struct {
		Schemas         map[string]identityAddressOpenAPISchema `json:"schemas"`
		SecuritySchemes map[string]json.RawMessage              `json:"securitySchemes"`
	} `json:"components"`
	Security []map[string][]string `json:"security"`
}

type identityAddressOpenAPIOperation struct {
	RequestBody *identityAddressOpenAPIRequestBody          `json:"requestBody"`
	Responses   map[string]identityAddressOpenAPIResponse   `json:"responses"`
	Security    []map[string][]string                       `json:"security"`
	Parameters  []identityAddressOpenAPIParameter           `json:"parameters"`
}

type identityAddressOpenAPIRequestBody struct {
	Required bool                                           `json:"required"`
	Content  map[string]identityAddressOpenAPIMediaType    `json:"content"`
}

type identityAddressOpenAPIResponse struct {
	Content map[string]identityAddressOpenAPIMediaType `json:"content"`
}

type identityAddressOpenAPIMediaType struct {
	Schema identityAddressOpenAPISchemaRef `json:"schema"`
}

type identityAddressOpenAPISchemaRef struct {
	Ref   string `json:"$ref"`
	OneOf []struct {
		Ref string `json:"$ref"`
	} `json:"oneOf"`
}

type identityAddressOpenAPISchema struct {
	Required   []string                                      `json:"required"`
	Properties map[string]identityAddressOpenAPIProperty    `json:"properties"`
	OneOf      []struct {
		Ref string `json:"$ref"`
	} `json:"oneOf"`
}

type identityAddressOpenAPIProperty struct {
	Type      json.RawMessage `json:"type"`
	Ref       string          `json:"$ref"`
	Pattern   string          `json:"pattern"`
	Enum      []string        `json:"enum"`
	WriteOnly bool            `json:"writeOnly"`
	ReadOnly  bool            `json:"readOnly"`
	Items     struct {
		Ref string `json:"$ref"`
	} `json:"items"`
}

type identityAddressOpenAPIParameter struct {
	Name     string `json:"name"`
	In       string `json:"in"`
	Required bool   `json:"required"`
}

func assertIdentityAddressOpenAPIContract(t *testing.T, data []byte) {
	t.Helper()
	var spec identityAddressOpenAPISpec
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatalf("decode detailed OpenAPI contract: %v", err)
	}

	operation := func(path, method string) identityAddressOpenAPIOperation {
		t.Helper()
		item, ok := spec.Paths[path]
		if !ok {
			t.Fatalf("OpenAPI contract is missing path %s", path)
		}
		op, ok := item[method]
		if !ok {
			t.Fatalf("OpenAPI contract is missing %s %s", strings.ToUpper(method), path)
		}
		return op
	}
	assertRequest := func(path, method, schemaName string) {
		t.Helper()
		op := operation(path, method)
		if op.RequestBody == nil || !op.RequestBody.Required {
			t.Fatalf("%s %s must require a request body", strings.ToUpper(method), path)
		}
		media, ok := op.RequestBody.Content["application/json"]
		if !ok || media.Schema.Ref != "#/components/schemas/"+schemaName {
			t.Fatalf("%s %s request schema = %q, want %s", strings.ToUpper(method), path, media.Schema.Ref, schemaName)
		}
	}
	assertResponse := func(path, method, status, schemaName string) {
		t.Helper()
		op := operation(path, method)
		response, ok := op.Responses[status]
		if !ok {
			t.Fatalf("%s %s is missing response %s", strings.ToUpper(method), path, status)
		}
		media, ok := response.Content["application/json"]
		if !ok || media.Schema.Ref != "#/components/schemas/"+schemaName {
			t.Fatalf("%s %s response %s schema = %q, want %s", strings.ToUpper(method), path, status, media.Schema.Ref, schemaName)
		}
	}
	assertNoContent := func(path, method, status string) {
		t.Helper()
		response, ok := operation(path, method).Responses[status]
		if !ok || len(response.Content) != 0 {
			t.Fatalf("%s %s response %s must have no content", strings.ToUpper(method), path, status)
		}
	}
	assertRequired := func(schemaName string, fields ...string) {
		t.Helper()
		schema, ok := spec.Components.Schemas[schemaName]
		if !ok {
			t.Fatalf("OpenAPI schema %s is missing", schemaName)
		}
		required := make(map[string]bool, len(schema.Required))
		for _, field := range schema.Required {
			required[field] = true
		}
		for _, field := range fields {
			if !required[field] {
				t.Fatalf("OpenAPI schema %s does not require %s", schemaName, field)
			}
		}
	}
	assertPropertyType := func(schemaName, propertyName, want string) {
		t.Helper()
		property, ok := spec.Components.Schemas[schemaName].Properties[propertyName]
		if !ok {
			t.Fatalf("OpenAPI schema %s is missing property %s", schemaName, propertyName)
		}
		var got string
		if err := json.Unmarshal(property.Type, &got); err != nil || got != want {
			t.Fatalf("OpenAPI schema %s.%s type = %s, want %s", schemaName, propertyName, property.Type, want)
		}
	}
	assertPropertyRef := func(schemaName, propertyName, want string) {
		t.Helper()
		property, ok := spec.Components.Schemas[schemaName].Properties[propertyName]
		if !ok || property.Ref != "#/components/schemas/"+want {
			t.Fatalf("OpenAPI schema %s.%s ref = %q, want %s", schemaName, propertyName, property.Ref, want)
		}
	}
	assertItemsRef := func(schemaName, propertyName, want string) {
		t.Helper()
		property, ok := spec.Components.Schemas[schemaName].Properties[propertyName]
		if !ok || property.Items.Ref != "#/components/schemas/"+want {
			t.Fatalf("OpenAPI schema %s.%s items ref = %q, want %s", schemaName, propertyName, property.Items.Ref, want)
		}
	}
	assertRequiredParameter := func(path, method, name, location string) {
		t.Helper()
		for _, parameter := range operation(path, method).Parameters {
			if parameter.Name == name && parameter.In == location && parameter.Required {
				return
			}
		}
		t.Fatalf("%s %s is missing required %s parameter %s", strings.ToUpper(method), path, location, name)
	}
	assertBearerCookieSecurity := func(path, method string) {
		t.Helper()
		security := operation(path, method).Security
		if len(security) != 2 {
			t.Fatalf("%s %s security alternatives = %d, want bearer and cookie", strings.ToUpper(method), path, len(security))
		}
		seen := map[string]bool{}
		for _, requirement := range security {
			if len(requirement) != 1 {
				t.Fatalf("%s %s has an unexpected security requirement: %#v", strings.ToUpper(method), path, requirement)
			}
			for scheme := range requirement {
				seen[scheme] = true
			}
		}
		if !seen["bearerAuth"] || !seen["cookieAuth"] || len(seen) != 2 {
			t.Fatalf("%s %s security must allow bearerAuth OR cookieAuth; got %#v", strings.ToUpper(method), path, seen)
		}
	}
	assertOptionalNonceSecurity := func(path, method string) {
		t.Helper()
		security := operation(path, method).Security
		bearer, anonymous := false, false
		for _, requirement := range security {
			if len(requirement) == 0 {
				anonymous = true
			}
			if len(requirement) == 1 {
				_, bearer = requirement["bearerAuth"]
			}
		}
		if len(security) != 2 || !bearer || !anonymous {
			t.Fatalf("%s %s must allow bearerAuth OR anonymous access for nonce issuance; got %#v", strings.ToUpper(method), path, security)
		}
	}

	// Request bodies and response DTOs are pinned to concrete component schemas.
	assertRequest("/v1/customer/addresses", "post", "SavedAddressInput")
	assertRequest("/v1/customer/addresses/{address_id}", "put", "SavedAddressInput")
	assertRequest("/v1/auth/identity-links/nonce", "post", "IdentityNonceRequest")
	assertRequest("/v1/auth/identity-links", "post", "ExternalIdentityRequest")
	assertRequest("/v1/auth/identity-links/login", "post", "ExternalIdentityRequest")
	assertResponse("/v1/customer/addresses", "get", "200", "SavedAddressList")
	assertResponse("/v1/customer/addresses", "post", "201", "SavedAddressResponse")
	assertResponse("/v1/customer/addresses/{address_id}", "put", "200", "SavedAddressResponse")
	assertNoContent("/v1/customer/addresses/{address_id}", "delete", "204")
	assertResponse("/v1/customer/addresses/{address_id}/default", "post", "200", "DefaultSavedAddressResponse")
	assertResponse("/v1/auth/identity-links/nonce", "post", "201", "IdentityNonceResponse")
	assertResponse("/v1/auth/identity-links", "post", "201", "IdentityLinkedResponse")
	assertResponse("/v1/auth/identity-links/login", "post", "200", "ExternalIdentityLoginResponse")
	assertResponse("/v1/orders/{order_id}/address", "get", "200", "OrderAddressSnapshotResponse")
	assertResponse("/v1/professional/orders/{order_id}/address", "get", "200", "OrderAddressSnapshotResponse")

	// Authenticated customer/order routes accept bearer or cookie sessions.
	for _, route := range []struct{ path, method string }{
		{"/v1/customer/addresses", "get"},
		{"/v1/customer/addresses", "post"},
		{"/v1/customer/addresses/{address_id}", "put"},
		{"/v1/customer/addresses/{address_id}", "delete"},
		{"/v1/customer/addresses/{address_id}/default", "post"},
		{"/v1/auth/identity-links", "post"},
		{"/v1/orders/{order_id}/address", "get"},
		{"/v1/professional/orders/{order_id}/address", "get"},
	} {
		assertBearerCookieSecurity(route.path, route.method)
	}
	assertOptionalNonceSecurity("/v1/auth/identity-links/nonce", "post")
	if len(operation("/v1/auth/identity-links/login", "post").Security) != 0 || len(spec.Security) != 0 {
		t.Fatal("external identity login must remain anonymous and must not inherit global authentication")
	}
	var cookieScheme struct {
		Description string `json:"description"`
	}
	if err := json.Unmarshal(spec.Components.SecuritySchemes["cookieAuth"], &cookieScheme); err != nil || !strings.Contains(cookieScheme.Description, "X-CSRF-Token") {
		t.Fatal("cookieAuth must document the CSRF token requirement for mutating browser requests")
	}

	// Required query and path parameters are part of the public request contract.
	for _, route := range []struct{ path, method string }{
		{"/v1/customer/addresses", "get"},
		{"/v1/customer/addresses", "post"},
		{"/v1/customer/addresses/{address_id}", "put"},
		{"/v1/customer/addresses/{address_id}", "delete"},
		{"/v1/customer/addresses/{address_id}/default", "post"},
	} {
		assertRequiredParameter(route.path, route.method, "market_code", "query")
		assertRequiredParameter(route.path, route.method, "locale", "query")
	}
	for _, route := range []struct{ path, method, parameter string }{
		{"/v1/customer/addresses/{address_id}", "put", "address_id"},
		{"/v1/customer/addresses/{address_id}", "delete", "address_id"},
		{"/v1/customer/addresses/{address_id}/default", "post", "address_id"},
		{"/v1/orders/{order_id}/address", "get", "order_id"},
		{"/v1/professional/orders/{order_id}/address", "get", "order_id"},
	} {
		assertRequiredParameter(route.path, route.method, route.parameter, "path")
	}

	// Request and response DTOs retain their required fields and sensitive-token boundaries.
	assertRequired("SavedAddressInput", "label", "address_line1", "locality", "country_code")
	assertRequired("IdentityNonceRequest", "provider", "purpose", "market_code", "locale")
	assertRequired("ExternalIdentityRequest", "provider", "market_code", "locale", "token")
	assertRequired("SavedAddress", "id", "label", "address_line1", "locality", "country_code", "formatted_address", "is_default", "created_at", "updated_at")
	assertRequired("SavedAddressList", "addresses")
	assertRequired("SavedAddressResponse", "address")
	assertRequired("DefaultSavedAddressResponse", "is_default")
	assertRequired("IdentityNonceResponse", "nonce", "expires_in_seconds")
	assertRequired("IdentityLinkedResponse", "linked")
	assertRequired("SessionTokens", "session_id", "access_token", "refresh_token", "access_expires_at", "refresh_expires_at")
	assertRequired("SessionCookieResponse", "session_id", "access_expires_at", "refresh_expires_at")
	assertRequired("OrderAddressSnapshot", "id", "label", "address_line1", "address_line2", "locality", "region", "postal_code", "country_code", "formatted_address", "latitude", "longitude")
	assertRequired("OrderAddressSnapshotResponse", "address")
	assertPropertyRef("SavedAddressResponse", "address", "SavedAddress")
	assertItemsRef("SavedAddressList", "addresses", "SavedAddress")
	assertPropertyRef("OrderAddressSnapshotResponse", "address", "OrderAddressSnapshot")
	assertPropertyType("IdentityNonceResponse", "expires_in_seconds", "integer")
	assertPropertyType("IdentityLinkedResponse", "linked", "boolean")
	assertPropertyType("DefaultSavedAddressResponse", "is_default", "boolean")
	assertPropertyType("SavedAddressInput", "country_code", "string")
	if spec.Components.Schemas["ExternalIdentityRequest"].Properties["token"].WriteOnly != true {
		t.Fatal("ExternalIdentityRequest.token must be writeOnly")
	}
	for _, tokenField := range []string{"access_token", "refresh_token"} {
		if spec.Components.Schemas["SessionTokens"].Properties[tokenField].ReadOnly != true {
			t.Fatalf("SessionTokens.%s must be readOnly", tokenField)
		}
	}
	loginSchema := spec.Components.Schemas["ExternalIdentityLoginResponse"]
	if len(loginSchema.OneOf) != 2 {
		t.Fatalf("ExternalIdentityLoginResponse must define token and cookie variants, got %#v", loginSchema.OneOf)
	}
	loginVariants := map[string]bool{}
	for _, variant := range loginSchema.OneOf {
		loginVariants[variant.Ref] = true
	}
	if !loginVariants["#/components/schemas/SessionTokens"] || !loginVariants["#/components/schemas/SessionCookieResponse"] {
		t.Fatalf("ExternalIdentityLoginResponse oneOf must reference SessionTokens and SessionCookieResponse, got %#v", loginVariants)
	}
}
