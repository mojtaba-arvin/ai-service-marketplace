package marketplace

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPlatformMarketTrafficClassHTTPPostgres(t *testing.T) {
	pool, ctx := openProviderMarketTestDB(t)
	store := &Store{DB: pool}
	identityID, err := newID()
	if err != nil { t.Fatal(err) }
	phone := fmt.Sprintf("+1998%011d", time.Now().UnixNano()%100_000_000_000)
	if _, err = pool.Exec(ctx, `INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)`, identityID, phone); err != nil { t.Fatal(err) }
	operator := Actor{SubjectID: identityID, TenantID: platformTenantID, Role: RoleOperator}
	if err = ensureTestOperatorGrants(ctx, pool, operator, ActionMarketConfigure); err != nil {
		t.Fatal(err)
	}
	session, err := store.IssueSession(ctx, VerifiedIdentity{phone: phone}, providerMarketTestSessionPepper, 15*time.Minute, 24*time.Hour)
	if err != nil { t.Fatal(err) }
	token := session.AccessToken
	marketCode := unusedProviderMarketCode(t, ctx, pool)
	if _, err := pool.Exec(ctx, `INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled) VALUES($1,'en','USD','UTC','legacy-unclassified',true)`, marketCode); err != nil { t.Fatal(err) }
	handler := &Handler{Store: store, SessionPepper: providerMarketTestSessionPepper}

	request := func(method, path, token, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}

	unauthenticated := request(http.MethodGet, platformMarketTrafficClassPrefix+marketCode+"/traffic-class", "", "")
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated read status=%d body=%s; want 401", unauthenticated.Code, unauthenticated.Body.String())
	}

	readBefore := request(http.MethodGet, platformMarketTrafficClassPrefix+marketCode+"/traffic-class", token, "")
	if readBefore.Code != http.StatusOK || readBefore.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unclassified market read status=%d headers=%v body=%s", readBefore.Code, readBefore.Header(), readBefore.Body.String())
	}
	var before marketTrafficClassResponse
	if err := json.Unmarshal(readBefore.Body.Bytes(), &before); err != nil {
		t.Fatal(err)
	}
	if before.MarketCode != marketCode || before.TrafficClass != nil {
		t.Fatalf("legacy market must remain explicitly unclassified: %+v", before)
	}

	set := request(http.MethodPut, platformMarketTrafficClassPrefix+marketCode+"/traffic-class", token, `{"traffic_class":"production"}`)
	if set.Code != http.StatusOK {
		t.Fatalf("set classification status=%d body=%s", set.Code, set.Body.String())
	}
	var configured marketTrafficClassResponse
	if err := json.Unmarshal(set.Body.Bytes(), &configured); err != nil {
		t.Fatal(err)
	}
	if configured.MarketCode != marketCode || configured.TrafficClass == nil || *configured.TrafficClass != TrafficClassProduction {
		t.Fatalf("unexpected classification response: %+v", configured)
	}

	readAfter := request(http.MethodGet, platformMarketTrafficClassPrefix+marketCode+"/traffic-class", token, "")
	if readAfter.Code != http.StatusOK {
		t.Fatalf("read configured classification status=%d body=%s", readAfter.Code, readAfter.Body.String())
	}
	var after marketTrafficClassResponse
	if err := json.Unmarshal(readAfter.Body.Bytes(), &after); err != nil {
		t.Fatal(err)
	}
	if after.TrafficClass == nil || *after.TrafficClass != TrafficClassProduction {
		t.Fatalf("configured class was not persisted: %+v", after)
	}

	invalid := request(http.MethodPut, platformMarketTrafficClassPrefix+marketCode+"/traffic-class", token, `{"traffic_class":"staging"}`)
	if invalid.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unsupported class status=%d body=%s; want 422", invalid.Code, invalid.Body.String())
	}
	reclassify := request(http.MethodPut, platformMarketTrafficClassPrefix+marketCode+"/traffic-class", token, `{"traffic_class":"demo"}`)
	if reclassify.Code != http.StatusConflict {
		t.Fatalf("reclassification status=%d body=%s; want 409", reclassify.Code, reclassify.Body.String())
	}
	unknownField := request(http.MethodPut, platformMarketTrafficClassPrefix+marketCode+"/traffic-class", token, `{"traffic_class":"test","tenant_id":"spoofed"}`)
	if unknownField.Code != http.StatusBadRequest {
		t.Fatalf("unknown request field status=%d body=%s; want 400", unknownField.Code, unknownField.Body.String())
	}
	missingMarket := request(http.MethodGet, platformMarketTrafficClassPrefix+"ZZ/traffic-class", token, "")
	if missingMarket.Code != http.StatusNotFound {
		t.Fatalf("unknown market status=%d body=%s; want 404", missingMarket.Code, missingMarket.Body.String())
	}
	methodNotAllowed := request(http.MethodPost, platformMarketTrafficClassPrefix+marketCode+"/traffic-class", token, `{}`)
	if methodNotAllowed.Code != http.StatusMethodNotAllowed || methodNotAllowed.Header().Get("Allow") != "GET, PUT" {
		t.Fatalf("unsupported method status=%d allow=%q body=%s", methodNotAllowed.Code, methodNotAllowed.Header().Get("Allow"), methodNotAllowed.Body.String())
	}
}
