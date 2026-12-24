package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func writeGeographyCatalog(t *testing.T, directory, marketCode string, regionActive bool) {
	t.Helper()
	document := map[string]any{
		"market_code": marketCode,
		"catalog_version": "test-v1",
		"default_locale": "en",
		"supported_locales": []string{"en", "es"},
		"nodes": []any{
			map[string]any{"code":"R1","parent_code":nil,"level":"region","active":regionActive,"sort_order":1,"labels":map[string]string{"en":"Region One","es":"Región Uno"}},
			map[string]any{"code":"C2","parent_code":"R1","level":"city","active":true,"sort_order":2,"labels":map[string]string{"en":"City Two","es":"Ciudad Dos"}},
			map[string]any{"code":"C1","parent_code":"R1","level":"city","active":true,"sort_order":1,"labels":map[string]string{"en":"City One","es":"Ciudad Uno"}},
			map[string]any{"code":"A1","parent_code":"C1","level":"area","active":true,"sort_order":1,"labels":map[string]string{"en":"Area One","es":"Área Uno"}},
		},
	}
	raw, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory,marketCode+".json"),raw,0600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadGeographyCatalogRejectsInvalidAndAmbiguousDocuments(t *testing.T) {
	dir := t.TempDir()
	if _, err := LoadGeographyCatalog(dir,"DE"); !errors.Is(err,ErrGeographyCatalogUnavailable) {
		t.Fatalf("missing catalog error = %v, want unavailable",err)
	}
	if err := os.WriteFile(filepath.Join(dir,"DE.json"),[]byte(`{"market_code":"DE","market_code":"FR"}`),0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadGeographyCatalog(dir,"DE"); !errors.Is(err,ErrGeographyCatalogUnavailable) {
		t.Fatalf("duplicate-key catalog error = %v, want unavailable",err)
	}
	if _, err := LoadGeographyCatalog(dir,"../DE"); !errors.Is(err,ErrGeographyCatalogUnavailable) {
		t.Fatalf("path-like market code error = %v, want unavailable",err)
	}
}

func TestGeographyCatalogResolvePageLocaleHierarchyAndPagination(t *testing.T) {
	dir := t.TempDir()
	writeGeographyCatalog(t,dir,"DE",true)
	catalog, err := LoadGeographyCatalog(dir,"DE")
	if err != nil {
		t.Fatal(err)
	}
	market := MarketConfig{Code:"DE",DefaultLocale:"en",Locales:[]string{"en","es"}}
	page, err := catalog.ResolvePage(market,"es","R1",1,0)
	if err != nil {
		t.Fatal(err)
	}
	if page.ResolvedLocale!="es" || page.Total!=2 || len(page.Nodes)!=1 || page.Nodes[0].Code!="C1" ||
		page.Nodes[0].Label!="Ciudad Uno" || page.NextOffset==nil || *page.NextOffset!=1 {
		t.Fatalf("unexpected first geography page: %+v",page)
	}
	next, err := catalog.ResolvePage(market,"fr","R1",1,1)
	if err != nil {
		t.Fatal(err)
	}
	if next.ResolvedLocale!="en" || len(next.Nodes)!=1 || next.Nodes[0].Code!="C2" || next.NextOffset!=nil {
		t.Fatalf("unsupported locale must resolve to default locale: %+v",next)
	}
	if _, err := catalog.ResolvePage(market,"en","missing",10,0); !errors.Is(err,ErrGeographyNodeUnavailable) {
		t.Fatalf("unknown parent error = %v, want unavailable",err)
	}
	leaf, err := catalog.ResolvePage(market,"en","A1",10,0)
	if err != nil || leaf.Total != 0 || len(leaf.Nodes) != 0 {
		t.Fatalf("active leaf parent should return a complete empty page: page=%+v err=%v",leaf,err)
	}
	if _, err := catalog.ResolvePage(market,"en","R1",101,0); !errors.Is(err,ErrInvalidGeographyRequest) {
		t.Fatalf("oversized page error = %v, want invalid request",err)
	}
	if _, err := catalog.ResolvePage(MarketConfig{Code:"FR",DefaultLocale:"en",Locales:[]string{"en"}}, "en","",10,0); !errors.Is(err,ErrGeographyCatalogUnavailable) {
		t.Fatalf("cross-market catalog error = %v, want unavailable",err)
	}
}

func TestGeographyCatalogHidesChildrenOfInactiveAncestors(t *testing.T) {
	dir := t.TempDir()
	writeGeographyCatalog(t,dir,"DE",false)
	catalog, err := LoadGeographyCatalog(dir,"DE")
	if err != nil {
		t.Fatal(err)
	}
	page, err := catalog.ResolvePage(MarketConfig{Code:"DE",DefaultLocale:"en",Locales:[]string{"en","es"}},"en","",50,0)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total!=0 || len(page.Nodes)!=0 {
		t.Fatalf("inactive region and descendants must be hidden: %+v",page)
	}
	if _, err := catalog.ResolvePage(MarketConfig{Code:"DE",DefaultLocale:"en",Locales:[]string{"en","es"}},"en","R1",50,0); !errors.Is(err,ErrGeographyNodeUnavailable) {
		t.Fatalf("inactive parent error = %v, want unavailable",err)
	}
}

func geographyTestMarketCode(t *testing.T, ctx context.Context, pool *pgxpool.Pool) string {
	t.Helper()
	const alphabet = "ABCDEFGHIJKLMNOP"
	for attempt := 0; attempt < 20; attempt++ {
		id, err := newID()
		if err != nil {
			t.Fatal(err)
		}
		var builder strings.Builder
		for _, digit := range id[:8] {
			index := strings.IndexRune("0123456789abcdef", digit)
			builder.WriteByte(alphabet[index])
		}
		code := builder.String()
		var exists bool
		if err := pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM markets WHERE code=$1)", code).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if !exists {
			return code
		}
	}
	t.Fatal("could not allocate a unique test market code")
	return ""
}
func TestMarketGeographyHTTPRouteAndUnavailableCatalog(t *testing.T) {
	dsn:=os.Getenv("TEST_DATABASE_URL")
	if dsn=="" { t.Skip("TEST_DATABASE_URL is not configured") }
	ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second)
	t.Cleanup(cancel)
	adminPool,err:=pgxpool.New(ctx,dsn)
	if err!=nil { t.Fatal(err) }
	t.Cleanup(adminPool.Close)
	schemaID,err:=newID()
	if err!=nil { t.Fatal(err) }
	schemaName:="geography_test_"+schemaID
	if _,err:=adminPool.Exec(ctx,"CREATE SCHEMA "+schemaName);err!=nil { t.Fatal(err) }
	t.Cleanup(func(){
		if _,err:=adminPool.Exec(context.Background(),"DROP SCHEMA "+schemaName+" CASCADE");err!=nil {
			t.Errorf("drop isolated geography test schema: %v",err)
		}
	})
	config,err:=pgxpool.ParseConfig(dsn)
	if err!=nil { t.Fatal(err) }
	config.ConnConfig.RuntimeParams["search_path"]=schemaName+",public"
	pool,err:=pgxpool.NewWithConfig(ctx,config)
	if err!=nil { t.Fatal(err) }
	t.Cleanup(pool.Close)
	for _,name:=range []string{"001_walking_skeleton.sql","004_catalog.sql","007_market_config.sql","008_catalog_localization.sql"} {
		raw,readErr:=os.ReadFile(filepath.Join("..","..","migrations",name))
		if readErr!=nil { t.Fatal(readErr) }
		if _,err=execMigrationScript(ctx,pool,raw);err!=nil { t.Fatalf("apply %s: %v",name,err) }
	}
	// This isolated legacy-market fixture predates migration 076; the read
	// path now selects the nullable classification column, so model that
	// additive column without installing unrelated provider foreign keys.
	if _,err=pool.Exec(ctx,`ALTER TABLE markets ADD COLUMN IF NOT EXISTS traffic_class text`);err!=nil { t.Fatal(err) }
	marketCode:=geographyTestMarketCode(t,ctx,pool)
	missingMarketCode:=geographyTestMarketCode(t,ctx,pool)
	for _,code:=range []string{marketCode,missingMarketCode} {
		if _,err=pool.Exec(ctx,`
			INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled)
			VALUES($1,'en','EUR','UTC','geography-test-v1',true)
		`,code);err!=nil { t.Fatal(err) }
		if _,err=pool.Exec(ctx,`
			INSERT INTO market_locales(market_code,locale,is_default) VALUES($1,'en',true)
		`,code);err!=nil { t.Fatal(err) }
		if _,err=pool.Exec(ctx,`
			INSERT INTO market_locales(market_code,locale,is_default) VALUES($1,'es',false)
		`,code);err!=nil { t.Fatal(err) }
	}
	if _,err=(&Store{DB:pool}).GetMarket(ctx,marketCode);err!=nil { t.Fatalf("GetMarket before geography HTTP request: %v",err) }
	dir:=t.TempDir()
	writeGeographyCatalog(t,dir,marketCode,true)
	t.Setenv("GEOGRAPHY_CATALOG_DIR",dir)
	handler:=&Handler{Store:&Store{DB:pool}}
	call:=func(path string)*httptest.ResponseRecorder {
		req:=httptest.NewRequest(http.MethodGet,path,nil)
		rec:=httptest.NewRecorder()
		handler.ServeHTTP(rec,req)
		return rec
	}
	response:=call("/v1/markets/"+marketCode+"/geography?locale=es&parent_code=R1&limit=1")
	if response.Code!=http.StatusOK {
		t.Fatalf("geography route status=%d body=%s",response.Code,response.Body.String())
	}
	var page GeographyPage
	if err:=json.Unmarshal(response.Body.Bytes(),&page);err!=nil { t.Fatal(err) }
	if page.MarketCode!=marketCode || page.ResolvedLocale!="es" || page.CatalogVersion!="test-v1" ||
		page.Total!=2 || len(page.Nodes)!=1 || page.Nodes[0].Code!="C1" {
		t.Fatalf("unexpected geography API response: %+v",page)
	}
	if cache:=response.Header().Get("Cache-Control");!strings.Contains(cache,"max-age=60") {
		t.Fatalf("successful geography response cache policy = %q",cache)
	}
	missing:=call("/v1/markets/"+missingMarketCode+"/geography")
	if missing.Code!=http.StatusServiceUnavailable || !strings.Contains(missing.Body.String(),"geography_catalog_unavailable") {
		t.Fatalf("unconfigured market catalog must be typed unavailable: status=%d body=%s",missing.Code,missing.Body.String())
	}
	unknownParent:=call("/v1/markets/"+marketCode+"/geography?parent_code=not-found")
	if unknownParent.Code!=http.StatusNotFound || !strings.Contains(unknownParent.Body.String(),"geography_node_unavailable") {
		t.Fatalf("unknown parent must be rejected: status=%d body=%s",unknownParent.Code,unknownParent.Body.String())
	}
	invalidParent:=call("/v1/markets/"+marketCode+"/geography?parent_code=bad%20code")
	if invalidParent.Code!=http.StatusBadRequest || !strings.Contains(invalidParent.Body.String(),"invalid_parent_code") {
		t.Fatalf("invalid parent syntax must be rejected: status=%d body=%s",invalidParent.Code,invalidParent.Body.String())
	}
	if _,err:=pool.Exec(ctx,"DELETE FROM market_locales WHERE market_code=$1",marketCode);err!=nil { t.Fatal(err) }
	if _,err:=pool.Exec(ctx,"DELETE FROM markets WHERE code=$1",marketCode);err!=nil { t.Fatal(err) }
	if _,err:=pool.Exec(ctx,"DELETE FROM market_locales WHERE market_code=$1",missingMarketCode);err!=nil { t.Fatal(err) }
	if _,err:=pool.Exec(ctx,"DELETE FROM markets WHERE code=$1",missingMarketCode);err!=nil { t.Fatal(err) }
}
