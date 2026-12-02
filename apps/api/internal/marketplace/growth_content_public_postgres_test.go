package marketplace

import (
	"context"
	"encoding/json"
	"errors"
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
		if stringContains(string(raw), private) {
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

func stringContains(value, part string) bool {
	return len(part) > 0 && len(value) >= len(part) && contains(value, part)
}

func contains(value, part string) bool {
	for i := 0; i+len(part) <= len(value); i++ {
		if value[i:i+len(part)] == part {
			return true
		}
	}
	return false
}
