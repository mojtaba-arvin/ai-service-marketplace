package marketplace

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/growthcontent"
)

func publicGrowthContentURL(key growthcontent.Key, serviceSlug, regionSlug string) string {
	return "/v1/public/growth-content/" + key.Market + "/" + key.Locale + "/" +
		key.Service + "/" + serviceSlug + "/" + key.Region + "/" + regionSlug
}

func TestPublicGrowthContentHTTPExactKeyCacheHostAndUnpublish(t *testing.T) {
	f := newGrowthContentFixture(t)
	ctx := context.Background()
	approved := f.createApproved(t)
	published, err := f.service.Publish(ctx, f.actor(f.publisher), approved.ID, time.Time{}, "publish public route fixture")
	if err != nil {
		t.Fatalf("publish fixture: %v", err)
	}
	handler := &Handler{Store: f.store}
	key := published.Page.Key
	path := publicGrowthContentURL(key, published.Page.ServiceSlug, published.Page.RegionSlug)

	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.Host = "poisoned.example"
	request.Header.Set("X-Forwarded-Host", "attacker.example")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("public route returned %d: %s", response.Code, response.Body.String())
	}
	if response.Header().Get("ETag") == "" ||
		response.Header().Get("Cache-Control") != growthcontent.PublicCacheControl ||
		response.Header().Get("CDN-Cache-Control") != "no-store" ||
		response.Header().Get("Surrogate-Control") != "no-store" ||
		response.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("unsafe public cache/security headers: %#v", response.Header())
	}
	var page growthcontent.PublicPage
	if err = json.Unmarshal(response.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.VersionID != published.ID || page.Key != key || page.ContentDigest == "" {
		t.Fatalf("public route returned wrong immutable version: %#v", page)
	}
	for _, private := range []string{f.tenant, f.author, f.reviewer, f.publisher, "tenant_id", "ai_provenance"} {
		if strings.Contains(response.Body.String(), private) {
			t.Fatalf("public route leaked private metadata %q: %s", private, response.Body.String())
		}
	}
	etag := response.Header().Get("ETag")

	poisonedAgain := httptest.NewRequest(http.MethodGet, path, nil)
	poisonedAgain.Host = "another-attacker.example"
	poisonedAgain.Header.Set("X-Forwarded-Host", "different-attacker.example")
	again := httptest.NewRecorder()
	handler.ServeHTTP(again, poisonedAgain)
	if again.Code != http.StatusOK || again.Header().Get("ETag") != etag {
		t.Fatalf("Host headers influenced public resolution: status=%d headers=%#v", again.Code, again.Header())
	}

	conditional := httptest.NewRequest(http.MethodGet, path, nil)
	conditional.Header.Set("If-None-Match", etag)
	notModified := httptest.NewRecorder()
	handler.ServeHTTP(notModified, conditional)
	if notModified.Code != http.StatusNotModified || notModified.Body.Len() != 0 ||
		notModified.Header().Get("ETag") != etag {
		t.Fatalf("conditional request did not return an empty 304: status=%d body=%s", notModified.Code, notModified.Body.String())
	}

	if _, err = f.service.Unpublish(ctx, f.actor(f.publisher), published.ID, "remove public page"); err != nil {
		t.Fatalf("unpublish: %v", err)
	}
	afterUnpublish := httptest.NewRecorder()
	handler.ServeHTTP(afterUnpublish, httptest.NewRequest(http.MethodGet, path, nil))
	if afterUnpublish.Code != http.StatusNotFound ||
		afterUnpublish.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unpublished page remained publicly visible or cacheable: status=%d headers=%#v", afterUnpublish.Code, afterUnpublish.Header())
	}
}

func TestPublicGrowthContentHTTPRechecksMarketServiceAndRegionEligibility(t *testing.T) {
	f := newGrowthContentFixture(t)
	ctx := context.Background()
	approved := f.createApproved(t)
	published, err := f.service.Publish(ctx, f.actor(f.publisher), approved.ID, time.Time{}, "publish eligibility fixture")
	if err != nil {
		t.Fatalf("publish fixture: %v", err)
	}
	handler := &Handler{Store: f.store}
	path := publicGrowthContentURL(published.Page.Key, published.Page.ServiceSlug, published.Page.RegionSlug)
	assertNotFound := func(label string) {
		t.Helper()
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusNotFound {
			t.Fatalf("%s remained publicly resolvable: status=%d body=%s", label, response.Code, response.Body.String())
		}
	}

	if _, err = f.pool.Exec(ctx, "UPDATE markets SET enabled=false WHERE code='OM'"); err != nil {
		t.Fatal(err)
	}
	assertNotFound("disabled market")
	if _, err = f.pool.Exec(ctx, "UPDATE markets SET enabled=true WHERE code='OM'"); err != nil {
		t.Fatal(err)
	}

	if _, err = f.pool.Exec(ctx, "UPDATE service_categories SET enabled=false WHERE id='growth-ac-repair'"); err != nil {
		t.Fatal(err)
	}
	assertNotFound("disabled service")
	if _, err = f.pool.Exec(ctx, "UPDATE service_categories SET enabled=true WHERE id='growth-ac-repair'"); err != nil {
		t.Fatal(err)
	}

	if _, err = f.pool.Exec(ctx, "UPDATE provider_service_areas SET active=false WHERE country_code='OM' AND region_code='Muscat'"); err != nil {
		t.Fatal(err)
	}
	assertNotFound("disabled region")
}

func TestPublicGrowthContentHTTPRejectsMalformedAndUnsupportedRequests(t *testing.T) {
	f := newGrowthContentFixture(t)
	approved := f.createApproved(t)
	if _, err := f.service.Publish(context.Background(), f.actor(f.publisher), approved.ID, time.Time{}, "publish malformed-path fixture"); err != nil {
		t.Fatalf("publish fixture: %v", err)
	}
	handler := &Handler{Store: f.store}
	key := growthcontent.Key{Market: "OM", Locale: "en", Service: "growth-ac-repair", Region: "Muscat"}
	path := publicGrowthContentURL(key, "ac-repair", "muscat")
	valid := httptest.NewRecorder()
	handler.ServeHTTP(valid, httptest.NewRequest(http.MethodGet, path, nil))
	if valid.Code != http.StatusOK {
		t.Fatalf("control request must resolve before malformed-path checks: status=%d body=%s", valid.Code, valid.Body.String())
	}

	post := httptest.NewRecorder()
	handler.ServeHTTP(post, httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}")))
	if post.Code != http.StatusMethodNotAllowed || post.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("public route must be GET-only: status=%d headers=%#v", post.Code, post.Header())
	}
	for _, malformed := range []string{
		publicGrowthContentURL(key, "../ac-repair", "muscat"),
		publicGrowthContentURL(key, "ac-repair", "../muscat"),
		publicGrowthContentURL(growthcontent.Key{Market: "AE", Locale: "en", Service: "growth-ac-repair", Region: "Muscat"}, "ac-repair", "muscat"),
		path + "?market=AE",
		path + "/extra",
		path + "/",
		"/" + path,
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, malformed, nil))
		if response.Code != http.StatusNotFound {
			t.Fatalf("malformed/non-exact public key %q returned %d: %s", malformed, response.Code, response.Body.String())
		}
	}
}


func TestPublicGrowthManifestHTTPHostCacheAndUnpublish(t *testing.T) {
	f := newGrowthContentFixture(t)
	ctx := context.Background()
	approved := f.createApproved(t)
	published, err := f.service.Publish(ctx, f.actor(f.publisher), approved.ID, time.Time{}, "publish public manifest fixture")
	if err != nil {
		t.Fatalf("publish fixture: %v", err)
	}
	handler := &Handler{Store: f.store}
	path := "/v1/public/growth-content/OM/sitemap-manifest?limit=10"

	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.Host = "poisoned.example"
	request.Header.Set("X-Forwarded-Host", "attacker.example")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("manifest returned %d: %s", response.Code, response.Body.String())
	}
	if response.Header().Get("ETag") == "" ||
		response.Header().Get("Cache-Control") != growthcontent.PublicCacheControl ||
		response.Header().Get("CDN-Cache-Control") != "no-store" ||
		response.Header().Get("Surrogate-Control") != "no-store" ||
		response.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("unsafe public manifest cache/security headers: %#v", response.Header())
	}
	var manifest growthcontent.PublicManifest
	if err = json.Unmarshal(response.Body.Bytes(), &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Market != "OM" || len(manifest.Pages) != 1 ||
		manifest.Pages[0].VersionID != published.ID || manifest.Pages[0].ContentDigest == "" {
		t.Fatalf("manifest returned wrong public page identity: %#v", manifest)
	}
	for _, private := range []string{f.tenant, f.author, f.reviewer, f.publisher, "tenant_id", "ai_provenance", "approval_reference"} {
		if strings.Contains(response.Body.String(), private) {
			t.Fatalf("manifest leaked private metadata %q: %s", private, response.Body.String())
		}
	}
	etag := response.Header().Get("ETag")

	conditional := httptest.NewRequest(http.MethodGet, path, nil)
	conditional.Header.Set("If-None-Match", etag)
	notModified := httptest.NewRecorder()
	handler.ServeHTTP(notModified, conditional)
	if notModified.Code != http.StatusNotModified || notModified.Body.Len() != 0 ||
		notModified.Header().Get("ETag") != etag {
		t.Fatalf("manifest conditional request did not return empty 304: status=%d body=%s", notModified.Code, notModified.Body.String())
	}

	post := httptest.NewRecorder()
	handler.ServeHTTP(post, httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}")))
	if post.Code != http.StatusMethodNotAllowed || post.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("manifest must be GET-only: status=%d headers=%#v", post.Code, post.Header())
	}
	for _, malformed := range []string{
		"/v1/public/growth-content/OM/sitemap-manifest?limit=0",
		"/v1/public/growth-content/OM/sitemap-manifest?limit=1001",
		"/v1/public/growth-content/OM/sitemap-manifest?cursor=not-a-cursor",
		"/v1/public/growth-content/OM/sitemap-manifest?market=AE",
		"/v1/public/growth-content/OM/sitemap-manifest?limit=1&limit=2",
	} {
		invalid := httptest.NewRecorder()
		handler.ServeHTTP(invalid, httptest.NewRequest(http.MethodGet, malformed, nil))
		if invalid.Code != http.StatusBadRequest {
			t.Fatalf("invalid manifest query %q returned %d: %s", malformed, invalid.Code, invalid.Body.String())
		}
	}

	if _, err = f.service.Unpublish(ctx, f.actor(f.publisher), published.ID, "remove manifest page"); err != nil {
		t.Fatalf("unpublish: %v", err)
	}
	afterUnpublish := httptest.NewRecorder()
	handler.ServeHTTP(afterUnpublish, httptest.NewRequest(http.MethodGet, path, nil))
	if afterUnpublish.Code != http.StatusOK || afterUnpublish.Header().Get("ETag") == etag {
		t.Fatalf("manifest did not invalidate after unpublish: status=%d headers=%#v", afterUnpublish.Code, afterUnpublish.Header())
	}
	var empty growthcontent.PublicManifest
	if err = json.Unmarshal(afterUnpublish.Body.Bytes(), &empty); err != nil {
		t.Fatal(err)
	}
	if len(empty.Pages) != 0 {
		t.Fatalf("unpublished page remained in manifest: %#v", empty.Pages)
	}
}
