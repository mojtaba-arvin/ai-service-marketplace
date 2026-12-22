package growthcontent

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func validPage(locale string) Page {
	return Page{
		Key:            Key{Market: "OM", Locale: locale, Service: "ac-repair", Region: "muscat"},
		Version:        1,
		ServiceSlug:    "air-conditioner-repair",
		RegionSlug:     "muscat",
		Title:          "Air conditioner repair in Muscat",
		Description:    "Qualified air conditioner repair services in Muscat with clear service scope.",
		StructuredData: []byte(`{"@context":"https://schema.org","@type":"Service","name":"Air conditioner repair"}`),
		Body:           "This service page explains the repair process, what customers can expect, preparation steps, service limitations, and how to request help. It contains substantive localized information rather than a duplicated keyword-only landing page. Customers should confirm the exact service scope before booking.",
		Status:         StatusPublished,
		PublishedAt:    time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		MarketEnabled:  true,
		LocaleEnabled:  true,
		ServiceVisible: true,
		RegionEnabled:  true,
	}
}

func TestResolveRequiresExactEligiblePublishedTuple(t *testing.T) {
	now := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	en := validPage("en")
	ar := validPage("ar")
	got, err := Resolve([]Page{en, ar}, en.Key, now)
	if err != nil || got.Locale != "en" {
		t.Fatalf("Resolve() = %#v, %v", got, err)
	}
	for _, mutate := range []func(*Page){
		func(p *Page) { p.MarketEnabled = false },
		func(p *Page) { p.LocaleEnabled = false },
		func(p *Page) { p.ServiceVisible = false },
		func(p *Page) { p.RegionEnabled = false },
		func(p *Page) { p.Status = StatusDraft },
		func(p *Page) { p.PublishedAt = now.Add(time.Hour) },
		func(p *Page) { p.ScheduledFor = now.Add(time.Hour) },
	} {
		p := validPage("en")
		mutate(&p)
		if _, err := Resolve([]Page{p}, p.Key, now); !errors.Is(err, ErrNotFound) {
			t.Fatalf("ineligible page was served: %v", err)
		}
	}
	otherMarket := validPage("en")
	otherMarket.Market = "DE"
	if _, err := Resolve([]Page{otherMarket}, en.Key, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-market fallback: %v", err)
	}
}

func TestResolveRejectsAmbiguousLiveVersions(t *testing.T) {
	p := validPage("en")
	duplicate := p
	duplicate.Version = 2
	if _, err := Resolve([]Page{p, duplicate}, p.Key, time.Now().UTC()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("duplicate live versions accepted: %v", err)
	}
}

func TestCanonicalURLUsesConfiguredHTTPSOrigin(t *testing.T) {
	p := validPage("en")
	got, err := CanonicalURL("https://market.example", p, time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC))
	want := "https://market.example/OM/en/services/air-conditioner-repair/muscat"
	if err != nil || got != want {
		t.Fatalf("CanonicalURL() = %q, %v; want %q", got, err, want)
	}
	for _, origin := range []string{
		"http://market.example",
		"https://user@market.example",
		"https://market.example/path",
		"https://market.example?x=1",
		"https://market.example#frag",
	} {
		if _, err := CanonicalURL(origin, p, time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted unsafe origin %q: %v", origin, err)
		}
	}
}

func TestAlternatesAreSameMarketServiceRegionAndEligibleOnly(t *testing.T) {
	now := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	en := validPage("en")
	ar := validPage("ar")
	de := validPage("de")
	de.Market = "DE"
	draft := validPage("fr")
	draft.Status = StatusDraft
	got := Alternates([]Page{de, ar, draft, en}, en, now)
	if len(got) != 2 || got[0].Locale != "ar" || got[1].Locale != "en" {
		t.Fatalf("unexpected alternates: %#v", got)
	}
}

func TestSitemapIsPublishedOnlyUniqueAndDeterministic(t *testing.T) {
	now := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	a := validPage("en")
	b := validPage("ar")
	draft := validPage("fr")
	draft.Status = StatusDraft
	got, err := Sitemap("https://market.example", []Page{b, draft, a, a}, now)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"https://market.example/OM/ar/services/air-conditioner-repair/muscat",
		"https://market.example/OM/en/services/air-conditioner-repair/muscat",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Sitemap() = %#v; want %#v", got, want)
	}
	conflict := a
	conflict.Version = 2
	if _, err := Sitemap("https://market.example", []Page{a, conflict}, now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("conflicting versions shared one canonical URL: %v", err)
	}
}

func TestValidateRejectsThinOrMalformedContent(t *testing.T) {
	p := validPage("en")
	if err := Validate(p); err != nil {
		t.Fatal(err)
	}
	p.Body = "thin"
	if !errors.Is(Validate(p), ErrInvalid) {
		t.Fatal("thin page accepted")
	}
	p = validPage("en")
	p.ServiceSlug = "../escape"
	if !errors.Is(Validate(p), ErrInvalid) {
		t.Fatal("unsafe slug accepted")
	}
	p = validPage("en")
	p.Market = "../OM"
	if !errors.Is(Validate(p), ErrInvalid) {
		t.Fatal("unsafe market segment accepted")
	}
	p = validPage("en")
	p.Locale = "en/OM"
	if !errors.Is(Validate(p), ErrInvalid) {
		t.Fatal("unsafe locale segment accepted")
	}
	p = validPage("en")
	p.Status = StatusDraft
	if _, err := CanonicalURL("https://market.example", p, time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)); !errors.Is(err, ErrInvalid) {
		t.Fatal("draft canonical URL accepted")
	}
}

func TestBuildMetadataUsesOnlyEligibleLocaleVersions(t *testing.T) {
	now := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	en := validPage("en")
	ar := validPage("ar")
	de := validPage("de")
	de.Market = "DE"
	draft := validPage("fr")
	draft.Status = StatusDraft
	got, err := BuildMetadata("https://market.example", en, []Page{de, draft, en, ar}, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != en.Title || got.Description != en.Description ||
		got.Canonical != "https://market.example/OM/en/services/air-conditioner-repair/muscat" {
		t.Fatalf("unexpected metadata: %#v", got)
	}
	if len(got.Alternates) != 2 || got.Alternates[0].Locale != "ar" || got.Alternates[1].Locale != "en" {
		t.Fatalf("unexpected locale alternates: %#v", got.Alternates)
	}
	if string(got.StructuredData) != string(en.StructuredData) {
		t.Fatal("structured data did not come from the selected version")
	}
	draft.Status = StatusScheduled
	if _, err := BuildMetadata("https://market.example", draft, []Page{draft}, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("not-yet-published page produced metadata: %v", err)
	}
}

func TestValidateRejectsNonObjectStructuredData(t *testing.T) {
	p := validPage("en")
	p.StructuredData = []byte("[]")
	if !errors.Is(Validate(p), ErrInvalid) {
		t.Fatal("non-object structured data accepted")
	}
}


func TestValidateAcceptsConfiguredMarketAndBCP47LocaleShape(t *testing.T) {
	p := validPage("zh-Hant-TW")
	p.Market = "MUSCAT"
	if err := Validate(p); err != nil {
		t.Fatalf("configured 2–8 letter market and BCP47 locale rejected: %v", err)
	}
}
