package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/growthcontent"
)

func TestPostgresPublicGrowthResolverRechecksEligibilityAndUnpublish(t *testing.T) {
	f := newGrowthContentFixture(t)
	ctx := context.Background()
	approved := f.createApproved(t)
	published, err := f.service.Publish(ctx, f.actor(f.publisher), approved.ID, time.Time{}, "publish public resolver fixture")
	if err != nil {
		t.Fatalf("publish fixture: %v", err)
	}
	resolver := growthcontent.PublicResolver{
		Repository: postgresGrowthContentRepository{store: f.store},
		Now:        func() time.Time { return f.now.Add(time.Minute) },
	}
	key := growthcontent.Key{Market: "OM", Locale: "en", Service: "growth-ac-repair", Region: "Muscat"}
	page, err := resolver.Resolve(ctx, key, "ac-repair", "muscat")
	if err != nil {
		t.Fatalf("resolve eligible published page: %v", err)
	}
	if page.VersionID != published.ID || page.Version != published.Page.Version || page.ContentDigest == "" || page.ETag == "" {
		t.Fatalf("public page identity or digest missing: %+v", page)
	}
	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{f.tenant, f.author, f.reviewer, f.publisher, "tenant_id", "ai_provenance"} {
		if strings.Contains(string(raw), private) {
			t.Fatalf("public response leaked private metadata %q: %s", private, raw)
		}
	}
	if _, err = resolver.Resolve(ctx, growthcontent.Key{Market: "OM", Locale: "ar", Service: "growth-ac-repair", Region: "Muscat"}, "ac-repair", "muscat"); !errors.Is(err, growthcontent.ErrNotFound) {
		t.Fatalf("locale fallback must not occur: %v", err)
	}
	if _, err = f.service.Unpublish(ctx, f.actor(f.publisher), published.ID, "remove public page"); err != nil {
		t.Fatalf("unpublish: %v", err)
	}
	if _, err = resolver.Resolve(ctx, key, "ac-repair", "muscat"); !errors.Is(err, growthcontent.ErrNotFound) {
		t.Fatalf("unpublished content remained publicly resolvable: %v", err)
	}
}



func TestPostgresPublicGrowthManifestPaginatesAndRechecksEligibility(t *testing.T) {
	f := newGrowthContentFixture(t)
	ctx := context.Background()
	approvedEnglish := f.createApproved(t)
	publishedEnglish, err := f.service.Publish(ctx, f.actor(f.publisher), approvedEnglish.ID, time.Time{}, "publish English sitemap fixture")
	if err != nil {
		t.Fatalf("publish English page: %v", err)
	}
	if _, err = f.pool.Exec(ctx, "INSERT INTO market_locales(market_code,locale,is_default) VALUES('OM','ar',false)"); err != nil {
		t.Fatal(err)
	}
	if _, err = f.pool.Exec(ctx, `
		INSERT INTO category_translations(market_code,category_id,locale,display_name,description)
		VALUES('OM','growth-ac-repair','ar','إصلاح المكيفات','خدمات إصلاح وصيانة المكيفات')
	`); err != nil {
		t.Fatal(err)
	}
	arabicPage := f.page()
	arabicPage.Key.Locale = "ar"
	arabicPage.Title = "إصلاح المكيفات في مسقط"
	arabicPage.Description = "خدمات إصلاح محلية موثوقة للمنازل والشركات في مسقط."
	arabicDraft, err := f.service.CreateDraft(ctx, f.actor(f.author), arabicPage, growthcontent.AIProvenance{})
	if err != nil {
		t.Fatalf("create Arabic draft: %v", err)
	}
	arabicSubmitted, err := f.service.Submit(ctx, f.actor(f.author), arabicDraft.ID)
	if err != nil {
		t.Fatalf("submit Arabic draft: %v", err)
	}
	arabicApproved, err := f.service.Review(ctx, f.actor(f.reviewer), arabicSubmitted.ID, true, "reviewed Arabic source content", "approval-growth-ar")
	if err != nil {
		t.Fatalf("review Arabic draft: %v", err)
	}
	publishedArabic, err := f.service.Publish(ctx, f.actor(f.publisher), arabicApproved.ID, time.Time{}, "publish Arabic sitemap fixture")
	if err != nil {
		t.Fatalf("publish Arabic page: %v", err)
	}

	resolver := growthcontent.PublicManifestResolver{
		Repository: postgresGrowthContentRepository{store: f.store},
		Now:        func() time.Time { return f.now.Add(time.Minute) },
	}
	first, err := resolver.List(ctx, "OM", "", 1)
	if err != nil {
		t.Fatalf("first manifest page: %v", err)
	}
	if first.Market != "OM" || len(first.Pages) != 1 || first.Pages[0].Key.Locale != "ar" ||
		first.Pages[0].VersionID != publishedArabic.ID || first.NextCursor == "" || first.ETag == "" {
		t.Fatalf("unexpected first manifest page: %#v", first)
	}
	second, err := resolver.List(ctx, "OM", first.NextCursor, 1)
	if err != nil {
		t.Fatalf("second manifest page: %v", err)
	}
	if len(second.Pages) != 1 || second.Pages[0].Key.Locale != "en" ||
		second.Pages[0].VersionID != publishedEnglish.ID || second.NextCursor != "" {
		t.Fatalf("unexpected second manifest page: %#v", second)
	}
	raw, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{f.tenant, f.author, f.reviewer, f.publisher, "tenant_id", "ai_provenance", "approval_reference"} {
		if strings.Contains(string(raw), private) {
			t.Fatalf("public manifest leaked private metadata %q: %s", private, raw)
		}
	}
	if _, err = resolver.List(ctx, "OM", "", 0); !errors.Is(err, growthcontent.ErrInvalid) {
		t.Fatalf("zero manifest limit must fail: %v", err)
	}
	if _, err = resolver.List(ctx, "OM", "not-a-cursor", 1); !errors.Is(err, growthcontent.ErrInvalid) {
		t.Fatalf("malformed manifest cursor must fail: %v", err)
	}
	if _, err = resolver.List(ctx, "DE", first.NextCursor, 1); !errors.Is(err, growthcontent.ErrInvalid) {
		t.Fatalf("manifest cursor must not cross markets: %v", err)
	}
	if _, err = resolver.List(ctx, "OM", "", growthcontent.PublicManifestMaxLimit+1); !errors.Is(err, growthcontent.ErrInvalid) {
		t.Fatalf("manifest limit above maximum must fail: %v", err)
	}

	if _, err = f.service.Unpublish(ctx, f.actor(f.publisher), publishedArabic.ID, "remove Arabic public page"); err != nil {
		t.Fatalf("unpublish Arabic page: %v", err)
	}
	afterUnpublish, err := resolver.List(ctx, "OM", "", 10)
	if err != nil {
		t.Fatalf("manifest after unpublish: %v", err)
	}
	if len(afterUnpublish.Pages) != 1 || afterUnpublish.Pages[0].Key.Locale != "en" ||
		afterUnpublish.ETag == first.ETag {
		t.Fatalf("unpublished locale remained in manifest or ETag did not change: %#v", afterUnpublish)
	}

	if _, err = f.pool.Exec(ctx, "UPDATE provider_service_areas SET active=false WHERE country_code='OM' AND region_code='Muscat'"); err != nil {
		t.Fatal(err)
	}
	afterEligibilityChange, err := resolver.List(ctx, "OM", "", 10)
	if err != nil {
		t.Fatalf("manifest after provider eligibility change: %v", err)
	}
	if len(afterEligibilityChange.Pages) != 0 {
		t.Fatalf("disabled provider region remained in public manifest: %#v", afterEligibilityChange.Pages)
	}
	if _, err = f.pool.Exec(ctx, "UPDATE provider_service_areas SET active=true WHERE country_code='OM' AND region_code='Muscat'"); err != nil {
		t.Fatal(err)
	}
	if _, err = f.pool.Exec(ctx, "UPDATE market_category_visibility SET visible=false WHERE market_code='OM' AND category_id='growth-ac-repair'"); err != nil {
		t.Fatal(err)
	}
	afterCatalogVisibilityChange, err := resolver.List(ctx, "OM", "", 10)
	if err != nil {
		t.Fatalf("manifest after catalog visibility change: %v", err)
	}
	if len(afterCatalogVisibilityChange.Pages) != 0 {
		t.Fatalf("hidden catalog category remained in public manifest: %#v", afterCatalogVisibilityChange.Pages)
	}
}
