package growthcontent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

type fakePublicContentRepository struct {
	version Version
	err error
	key Key
	serviceSlug string
	regionSlug string
	calls int
}

func (f *fakePublicContentRepository) ResolvePublic(_ context.Context, key Key, serviceSlug, regionSlug string, _ time.Time) (Version, error) {
	f.calls++
	f.key, f.serviceSlug, f.regionSlug = key, serviceSlug, regionSlug
	if f.err != nil {
		return Version{}, f.err
	}
	return f.version, nil
}

func validPublicPage(now time.Time) Version {
	return Version{
		ID: "published-version-123",
		TenantID: "private-tenant",
		Page: Page{
			TenantID: "private-tenant",
			Key: Key{Market: "OM", Locale: "en", Service: "service-1", Region: "Muscat"},
			Version: 3, ServiceSlug: "ac-repair", RegionSlug: "muscat",
			Title: "Air conditioner repair in Muscat",
			Description: "Verified local repair services for homes and businesses in Muscat.",
			StructuredData: json.RawMessage(`{"@type":"Service","name":"Air conditioner repair"}`),
			Body: strings.Repeat("Qualified local technicians provide careful diagnostics, transparent estimates, and reliable repairs for homes and businesses in Muscat. ", 3),
			Status: StatusPublished, PublishedAt: now.Add(-time.Hour),
			MarketEnabled: true, LocaleEnabled: true, ServiceVisible: true, RegionEnabled: true,
		},
		AuthorIdentityID: "private-author",
		ReviewerIdentityID: "private-reviewer",
		PublisherIdentityID: "private-publisher",
		AIProvenance: AIProvenance{Origin: "ai", Provider: "private-provider", Model: "private-model"},
	}
}

func TestPublicResolverReturnsBoundedMetadataFreeVersionAndStableValidators(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	repository := &fakePublicContentRepository{version: validPublicPage(now)}
	resolver := PublicResolver{Repository: repository, Now: func() time.Time { return now }}
	key := Key{Market: "OM", Locale: "en", Service: "service-1", Region: "Muscat"}
	page, err := resolver.Resolve(context.Background(), key, "ac-repair", "muscat")
	if err != nil {
		t.Fatalf("resolve public page: %v", err)
	}
	if page.VersionID != "published-version-123" || page.Version != 3 {
		t.Fatalf("immutable version identity missing: %+v", page)
	}
	if page.ContentDigest == "" || page.ETag != "\"" + page.ContentDigest + "\"" {
		t.Fatalf("content digest/ETag missing: %+v", page)
	}
	if page.CacheControl != "public, max-age=0, must-revalidate" {
		t.Fatalf("unsafe public cache policy: %q", page.CacheControl)
	}
	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"private-tenant", "private-author", "private-reviewer", "private-publisher", "private-provider", "ai_provenance", "tenant_id"} {
		if strings.Contains(string(raw), private) {
			t.Fatalf("public representation leaked private field %q: %s", private, raw)
		}
	}
	again, err := resolver.Resolve(context.Background(), key, "ac-repair", "muscat")
	if err != nil || again.ContentDigest != page.ContentDigest || again.ETag != page.ETag {
		t.Fatalf("same immutable content must have stable validators: first=%+v second=%+v err=%v", page, again, err)
	}
	if repository.calls != 2 || repository.key != key || repository.serviceSlug != "ac-repair" || repository.regionSlug != "muscat" {
		t.Fatalf("resolver did not pass the exact public key: %+v", repository)
	}
}

func TestPublicResolverFailsClosedForUnpublishedOrMismatchedContent(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	key := Key{Market: "OM", Locale: "en", Service: "service-1", Region: "Muscat"}
	tests := []struct {
		name string
		mutate func(*Version)
		want error
	}{
		{name: "unpublished", mutate: func(v *Version) { v.Page.Status = StatusUnpublished }, want: ErrNotFound},
		{name: "retired", mutate: func(v *Version) { v.Page.Status = StatusRetired }, want: ErrNotFound},
		{name: "scheduled", mutate: func(v *Version) { v.Page.ScheduledFor = now.Add(time.Hour) }, want: ErrNotFound},
		{name: "wrong market", mutate: func(v *Version) { v.Page.Market = "AE" }, want: ErrNotFound},
		{name: "wrong locale", mutate: func(v *Version) { v.Page.Locale = "ar" }, want: ErrNotFound},
		{name: "wrong service", mutate: func(v *Version) { v.Page.Service = "other-service" }, want: ErrNotFound},
		{name: "wrong region", mutate: func(v *Version) { v.Page.Region = "Sohar" }, want: ErrNotFound},
		{name: "disabled market", mutate: func(v *Version) { v.Page.MarketEnabled = false }, want: ErrNotFound},
		{name: "disabled locale", mutate: func(v *Version) { v.Page.LocaleEnabled = false }, want: ErrNotFound},
		{name: "hidden service", mutate: func(v *Version) { v.Page.ServiceVisible = false }, want: ErrNotFound},
		{name: "disabled region", mutate: func(v *Version) { v.Page.RegionEnabled = false }, want: ErrNotFound},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			version := validPublicPage(now)
			test.mutate(&version)
			resolver := PublicResolver{Repository: &fakePublicContentRepository{version: version}, Now: func() time.Time { return now }}
			_, err := resolver.Resolve(context.Background(), key, "ac-repair", "muscat")
			if !errors.Is(err, test.want) {
				t.Fatalf("expected %v, got %v", test.want, err)
			}
		})
	}
}

func TestPublicResolverRejectsInvalidInputsAndOversizedStructuredData(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	repository := &fakePublicContentRepository{version: validPublicPage(now)}
	resolver := PublicResolver{Repository: repository, Now: func() time.Time { return now }}
	key := Key{Market: "OM", Locale: "en", Service: "service-1", Region: "Muscat"}
	if _, err := resolver.Resolve(context.Background(), Key{Market: "om", Locale: "en", Service: "service-1", Region: "Muscat"}, "ac-repair", "muscat"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("lowercase market must be rejected: %v", err)
	}
	if _, err := resolver.Resolve(context.Background(), key, "../ac-repair", "muscat"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("non-canonical service slug must be rejected: %v", err)
	}
	version := validPublicPage(now)
	version.Page.StructuredData = json.RawMessage(`{"content":"` + strings.Repeat("x", 17000) + `"}`)
	repository.version = version
	if _, err := resolver.Resolve(context.Background(), key, "ac-repair", "muscat"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("oversized structured data must be rejected: %v", err)
	}
	version = validPublicPage(now)
	version.Page.Body = strings.Replace(version.Page.Body, "Qualified", "<script>unsafe()</script>", 1)
	repository.version = version
	if _, err := resolver.Resolve(context.Background(), key, "ac-repair", "muscat"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("HTML markup in public text must be rejected: %v", err)
	}
	version = validPublicPage(now)
	version.Page.Body = strings.Repeat("qualified service content ", 3000)
	repository.version = version
	if _, err := resolver.Resolve(context.Background(), key, "ac-repair", "muscat"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("oversized public body must be rejected: %v", err)
	}
	version = validPublicPage(now)
	version.Page.StructuredData = json.RawMessage(`{"name":"</script><script>unsafe()</script>"}`)
	repository.version = version
	page, err := resolver.Resolve(context.Background(), key, "ac-repair", "muscat")
	if err != nil {
		t.Fatalf("safe structured JSON should remain available: %v", err)
	}
	if strings.Contains(string(page.StructuredData), "<script") || !strings.Contains(string(page.StructuredData), "\\u003c") {
		t.Fatalf("structured JSON was not safely canonicalized: %s", page.StructuredData)
	}
	version = validPublicPage(now)
	version.Page.Body = strings.Replace(version.Page.Body, "Qualified", "[unsafe](javascript:alert(1))", 1)
	repository.version = version
	if _, err = resolver.Resolve(context.Background(), key, "ac-repair", "muscat"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("active Markdown links must be rejected at the public boundary: %v", err)
	}
	for _, scheme := range []string{"javascript:", "vbscript:", "data:"} {
		version = validPublicPage(now)
		version.Page.StructuredData = json.RawMessage(`{"url":"` + scheme + `alert(1)"}`)
		repository.version = version
		if _, err = resolver.Resolve(context.Background(), key, "ac-repair", "muscat"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("active structured-data URL scheme %q must be rejected: %v", scheme, err)
		}
	}
}
