package marketplace

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func newOrderChatSupportAccessTestStore(t *testing.T) (*Store, *pgxpool.Pool) {
	t.Helper()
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
	schema := fmt.Sprintf("order_chat_support_access_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
		t.Fatal(err)
	}
	for _, statement := range []string{
		`CREATE TABLE phone_identities (id text PRIMARY KEY, phone_e164 text NOT NULL UNIQUE)`,
		`CREATE TABLE auth_devices (id text PRIMARY KEY, revoked_at timestamptz)`,
		`CREATE TABLE auth_sessions (id text PRIMARY KEY, family_id text NOT NULL, phone_identity_id text NOT NULL, device_id text, access_token_hash bytea NOT NULL, refresh_token_hash bytea NOT NULL, access_expires_at timestamptz NOT NULL, refresh_expires_at timestamptz NOT NULL, revoked_at timestamptz)`,
		`CREATE TABLE orders (id text NOT NULL, tenant_id text NOT NULL, PRIMARY KEY (tenant_id,id))`,
		`CREATE TABLE identity_memberships (id text PRIMARY KEY, identity_id text NOT NULL, tenant_id text NOT NULL, role text NOT NULL, status text NOT NULL)`,
		`CREATE TABLE support_agents (tenant_id text NOT NULL, identity_id text NOT NULL, active boolean NOT NULL, PRIMARY KEY (tenant_id,identity_id))`,
		`CREATE TABLE support_agent_action_grants (id text PRIMARY KEY, tenant_id text NOT NULL, identity_id text NOT NULL, action text NOT NULL, revoked_at timestamptz)`,
		`CREATE TABLE support_agent_permission_events (id bigserial PRIMARY KEY, action text NOT NULL)`,
		`CREATE TABLE operator_action_grants (id text PRIMARY KEY, tenant_id text NOT NULL, identity_id text NOT NULL, action text NOT NULL, revoked_at timestamptz)`,
		`CREATE TABLE operator_permission_events (id bigserial PRIMARY KEY, action text NOT NULL)`,
		`CREATE TABLE order_chat_messages (id text PRIMARY KEY, tenant_id text NOT NULL, order_id text NOT NULL, sender_identity_id text NOT NULL, sender_role text NOT NULL)`,
		`CREATE TABLE order_chat_audit_events (event_id bigserial PRIMARY KEY, tenant_id text NOT NULL, order_id text NOT NULL, actor_identity_id text NOT NULL, actor_role text NOT NULL, action text NOT NULL)`,
	} {
		if _, err := pool.Exec(ctx, statement); err != nil {
			pool.Close()
			_, _ = admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
			admin.Close()
			t.Fatalf("create support access test schema: %v", err)
		}
	}
	migration, err := os.ReadFile(filepath.Join("..", "..", "migrations", "101_order_chat_support_access.sql"))
	if err != nil {
		pool.Close()
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(migration), pgx.QueryExecModeSimpleProtocol); err != nil {
		pool.Close()
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
		t.Fatalf("apply support access migration: %v", err)
	}
	for _, identity := range []struct{ id, phone string }{{"operator-1", "+4915111111111"}, {"support-1", "+4915222222222"}} {
		if _, err := pool.Exec(ctx, "INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)", identity.id, identity.phone); err != nil {
			pool.Close()
			_, _ = admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
			admin.Close()
			t.Fatal(err)
		}
	}
	for _, statement := range []string{
		`INSERT INTO orders(id,tenant_id) VALUES('order-1','tenant-1')`,
		`INSERT INTO identity_memberships(id,identity_id,tenant_id,role,status) VALUES
			 ('operator-membership','operator-1','tenant-1','operator','active'),
			 ('support-membership','support-1','tenant-1','support','active')`,
		`INSERT INTO support_agents(tenant_id,identity_id,active) VALUES('tenant-1','support-1',true)`,
		`INSERT INTO operator_action_grants(id,tenant_id,identity_id,action) VALUES
			 ('operator-chat-support-grant','tenant-1','operator-1','order_chat:support:grant')`,
	} {
		if _, err := pool.Exec(ctx, statement); err != nil {
			pool.Close()
			_, _ = admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
			admin.Close()
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		pool.Close()
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		_, _ = admin.Exec(cleanupCtx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
	})
	return &Store{DB: pool}, pool
}

func TestOrderChatSupportAccessGrantAndRevokeAreIdempotent(t *testing.T) {
	store, pool := newOrderChatSupportAccessTestStore(t)
	ctx := context.Background()
	actor := Actor{TenantID: "tenant-1", SubjectID: "operator-1", Role: RoleOperator}
	input := OrderChatSupportAccessGrantInput{
		OrderID: "order-1", SupportIdentityID: "support-1",
		AccessLevel: orderChatSupportAccessReadSend,
		ReasonCode: "support_case_investigation",
		ExpiresAt: time.Now().UTC().Add(time.Hour),
		IdempotencyKey: strings.Repeat("g", 20),
	}
	grant, replayed, err := store.GrantOrderChatSupportAccess(ctx, actor, input)
	if err != nil || replayed {
		t.Fatalf("grant = (%+v,%v,%v)", grant, replayed, err)
	}
	if len(grant.ID) != 32 || grant.AccessLevel != orderChatSupportAccessReadSend ||
		grant.SupportIdentityID != input.SupportIdentityID || grant.RevokedAt != nil {
		t.Fatalf("unexpected support grant: %+v", grant)
	}
	replay, replayed, err := store.GrantOrderChatSupportAccess(ctx, actor, input)
	if err != nil || !replayed || replay.ID != grant.ID {
		t.Fatalf("grant replay = (%+v,%v,%v)", replay, replayed, err)
	}
	conflicting := input
	conflicting.AccessLevel = orderChatSupportAccessRead
	if _, _, err := store.GrantOrderChatSupportAccess(ctx, actor, conflicting); err != ErrOrderChatSupportAccessConflict {
		t.Fatalf("grant idempotency payload conflict = %v", err)
	}
	var grantEvents int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM order_chat_support_access_events WHERE grant_id=$1 AND action='grant'", grant.ID).Scan(&grantEvents); err != nil || grantEvents != 1 {
		t.Fatalf("grant audit events=%d err=%v, want exactly one", grantEvents, err)
	}

	revokeInput := OrderChatSupportAccessRevokeInput{
		OrderID: "order-1", GrantID: grant.ID, ReasonCode: "support_case_closed",
		IdempotencyKey: strings.Repeat("r", 20),
	}
	revoked, replayed, err := store.RevokeOrderChatSupportAccess(ctx, actor, revokeInput)
	if err != nil || replayed || revoked.RevokedAt == nil || revoked.RevokedByIdentityID != actor.SubjectID {
		t.Fatalf("revoke = (%+v,%v,%v)", revoked, replayed, err)
	}
	revokeReplay, replayed, err := store.RevokeOrderChatSupportAccess(ctx, actor, revokeInput)
	if err != nil || !replayed || revokeReplay.ID != grant.ID {
		t.Fatalf("revoke replay = (%+v,%v,%v)", revokeReplay, replayed, err)
	}
	otherRevoke := revokeInput
	otherRevoke.IdempotencyKey = strings.Repeat("x", 20)
	if _, _, err := store.RevokeOrderChatSupportAccess(ctx, actor, otherRevoke); err != ErrOrderChatSupportAccessAlreadyRevoked {
		t.Fatalf("second distinct revoke = %v", err)
	}
	var events int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM order_chat_support_access_events WHERE grant_id=$1", grant.ID).Scan(&events); err != nil || events != 2 {
		t.Fatalf("grant/revoke audit events=%d err=%v, want two", events, err)
	}
}

func TestOrderChatSupportAccessRequiresActiveSameTenantSupportAndOperatorGrant(t *testing.T) {
	store, pool := newOrderChatSupportAccessTestStore(t)
	ctx := context.Background()
	actor := Actor{TenantID: "tenant-1", SubjectID: "operator-1", Role: RoleOperator}
	input := OrderChatSupportAccessGrantInput{
		OrderID: "order-1", SupportIdentityID: "support-1",
		AccessLevel: orderChatSupportAccessRead, ReasonCode: "service_dispute",
		ExpiresAt: time.Now().UTC().Add(time.Hour), IdempotencyKey: strings.Repeat("s", 20),
	}
	if _, _, err := store.GrantOrderChatSupportAccess(ctx, Actor{TenantID: actor.TenantID, SubjectID: actor.SubjectID, Role: RoleCustomer}, input); err != ErrForbidden {
		t.Fatalf("non-operator grant = %v, want forbidden", err)
	}
	if _, _, err := store.GrantOrderChatSupportAccess(ctx, actor, OrderChatSupportAccessGrantInput{
		OrderID: input.OrderID, SupportIdentityID: input.SupportIdentityID,
		AccessLevel: input.AccessLevel, ReasonCode: input.ReasonCode,
		ExpiresAt: time.Now().UTC().Add(-time.Minute), IdempotencyKey: strings.Repeat("e", 20),
	}); err != ErrOrderChatSupportAccessInvalid {
		t.Fatalf("expired grant input = %v, want invalid", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE support_agents SET active=false WHERE tenant_id='tenant-1' AND identity_id='support-1'"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.GrantOrderChatSupportAccess(ctx, actor, input); err != ErrForbidden {
		t.Fatalf("inactive support agent grant = %v, want forbidden", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE support_agents SET active=true WHERE tenant_id='tenant-1' AND identity_id='support-1'"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE identity_memberships SET status='inactive' WHERE identity_id='support-1' AND tenant_id='tenant-1'"); err != nil {
		t.Fatal(err)
	}
	membershipDenied := input
	membershipDenied.IdempotencyKey = strings.Repeat("m", 20)
	if _, _, err := store.GrantOrderChatSupportAccess(ctx, actor, membershipDenied); err != ErrForbidden {
		t.Fatalf("inactive support membership grant = %v, want forbidden", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE identity_memberships SET status='active' WHERE identity_id='support-1' AND tenant_id='tenant-1'"); err != nil {
		t.Fatal(err)
	}
	missingOrder := input
	missingOrder.OrderID = "order-not-in-tenant"
	missingOrder.IdempotencyKey = strings.Repeat("o", 20)
	if _, _, err := store.GrantOrderChatSupportAccess(ctx, actor, missingOrder); err != ErrOrderChatSupportAccessNotFound {
		t.Fatalf("missing order grant = %v, want not found", err)
	}
	if _, _, err := store.RevokeOrderChatSupportAccess(ctx, actor, OrderChatSupportAccessRevokeInput{
		OrderID: "order-1", GrantID: "0123456789abcdef0123456789abcdef", ReasonCode: "support_case_closed",
		IdempotencyKey: strings.Repeat("r", 20),
	}); err != ErrOrderChatSupportAccessNotFound {
		t.Fatalf("unknown grant revoke = %v, want not found", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE operator_action_grants SET revoked_at=now() WHERE identity_id='operator-1' AND action='order_chat:support:grant'"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.GrantOrderChatSupportAccess(ctx, actor, input); err != ErrForbidden {
		t.Fatalf("operator without explicit action grant = %v, want forbidden", err)
	}

}

func TestOrderChatSupportAccessHTTPGrantAndRevoke(t *testing.T) {
	store, pool := newOrderChatSupportAccessTestStore(t)
	ctx := context.Background()
	pepper := []byte(strings.Repeat("p", 32))
	token := "order-chat-support-access-http-token"
	sessionID := "order-chat-support-access-http-session"
	if _, err := pool.Exec(ctx, `
		INSERT INTO auth_sessions(
			id,family_id,phone_identity_id,access_token_hash,refresh_token_hash,
			access_expires_at,refresh_expires_at
		) VALUES($1,$2,'operator-1',$3,$4,now()+interval '1 hour',now()+interval '2 hours')
	`, sessionID, "family-"+sessionID, sessionDigest(token, pepper), sessionDigest("refresh-"+token, pepper)); err != nil {
		t.Fatal(err)
	}
	handler := &Handler{Store: store, SessionPepper: pepper, DefaultTenantID: "tenant-1"}
	expiresAt := time.Now().UTC().Add(time.Hour).Format(time.RFC3339Nano)
	grantBody := `{"support_identity_id":"support-1","access_level":"read_send","reason_code":"support_case_investigation","expires_at":"` + expiresAt + `"}`
	call := func(method, path, body, key string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+token)
		if key != "" {
			request.Header.Set("Idempotency-Key", key)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	grantKey := strings.Repeat("g", 20)
	grantResponse := call(http.MethodPost, "/v1/operator/orders/order-1/chat/support-access", grantBody, grantKey)
	if grantResponse.Code != http.StatusCreated {
		t.Fatalf("support grant HTTP status=%d body=%s", grantResponse.Code, grantResponse.Body.String())
	}
	var grantEnvelope struct {
		Grant    OrderChatSupportAccessGrant `json:"grant"`
		Replayed bool                        `json:"replayed"`
	}
	if err := json.Unmarshal(grantResponse.Body.Bytes(), &grantEnvelope); err != nil || grantEnvelope.Grant.ID == "" || grantEnvelope.Replayed {
		t.Fatalf("support grant response=%+v err=%v", grantEnvelope, err)
	}
	replayResponse := call(http.MethodPost, "/v1/operator/orders/order-1/chat/support-access", grantBody, grantKey)
	if replayResponse.Code != http.StatusOK || !strings.Contains(replayResponse.Body.String(), `"replayed":true`) {
		t.Fatalf("support grant replay status=%d body=%s", replayResponse.Code, replayResponse.Body.String())
	}
	revokePath := "/v1/operator/orders/order-1/chat/support-access/" + grantEnvelope.Grant.ID + "/revoke"
	revokeBody := `{"reason_code":"support_case_closed"}`
	revokeKey := strings.Repeat("r", 20)
	revokeResponse := call(http.MethodPost, revokePath, revokeBody, revokeKey)
	if revokeResponse.Code != http.StatusOK || !strings.Contains(revokeResponse.Body.String(), `"revoked_at"`) {
		t.Fatalf("support revoke status=%d body=%s", revokeResponse.Code, revokeResponse.Body.String())
	}
	revokeReplay := call(http.MethodPost, revokePath, revokeBody, revokeKey)
	if revokeReplay.Code != http.StatusOK || !strings.Contains(revokeReplay.Body.String(), `"replayed":true`) {
		t.Fatalf("support revoke replay status=%d body=%s", revokeReplay.Code, revokeReplay.Body.String())
	}
	wrongOrder := call(http.MethodPost, "/v1/operator/orders/order-2/chat/support-access/"+grantEnvelope.Grant.ID+"/revoke", revokeBody, strings.Repeat("x", 20))
	if wrongOrder.Code != http.StatusNotFound {
		t.Fatalf("cross-order revoke status=%d body=%s, want 404", wrongOrder.Code, wrongOrder.Body.String())
	}
	method := call(http.MethodGet, "/v1/operator/orders/order-1/chat/support-access", "", "")
	if method.Code != http.StatusMethodNotAllowed {
		t.Fatalf("unsupported support grant method status=%d", method.Code)
	}
	if _, err := pool.Exec(ctx, "UPDATE operator_action_grants SET revoked_at=now() WHERE identity_id='operator-1' AND action='order_chat:support:grant'"); err != nil {
		t.Fatal(err)
	}
	denied := call(http.MethodPost, "/v1/operator/orders/order-1/chat/support-access", grantBody, strings.Repeat("z", 20))
	if denied.Code != http.StatusForbidden {
		t.Fatalf("operator without grant action status=%d body=%s, want 403", denied.Code, denied.Body.String())
	}
}
