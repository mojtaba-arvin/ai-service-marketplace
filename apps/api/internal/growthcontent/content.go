// Package growthcontent contains deterministic, fail-closed public content
// resolution primitives. Catalog and market configuration eligibility must be
// supplied by their owning public boundaries; this package never infers it.
package growthcontent

import (
	"errors"
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

type Status string

const (
	StatusDraft      Status = "draft"
	StatusSubmitted  Status = "submitted"
	StatusApproved   Status = "approved"
	StatusRejected   Status = "rejected"
	StatusScheduled  Status = "scheduled"
	StatusPublished  Status = "published"
	StatusUnpublished Status = "unpublished"
	StatusRetired    Status = "retired"
	StatusCancelled  Status = "cancelled"
)

var (
	ErrNotFound = errors.New("published content not found")
	ErrInvalid  = errors.New("invalid growth content")
	slugPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*// Package growthcontent contains deterministic, fail-closed public content
// resolution primitives. Catalog and market configuration eligibility must be
// supplied by their owning public boundaries; this package never infers it.
package growthcontent

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

type Status string

const (
	StatusDraft      Status = "draft"
	StatusSubmitted  Status = "submitted"
	StatusApproved   Status = "approved"
	StatusRejected   Status = "rejected"
	StatusScheduled  Status = "scheduled"
	StatusPublished  Status = "published"
	StatusUnpublished Status = "unpublished"
	StatusRetired    Status = "retired"
	StatusCancelled  Status = "cancelled"
)

var (
	ErrNotFound = errors.New("published content not found")
	ErrInvalid  = errors.New("invalid growth content")
	)
	marketPattern = regexp.MustCompile(`^[A-Z]{2}// Package growthcontent contains deterministic, fail-closed public content
// resolution primitives. Catalog and market configuration eligibility must be
// supplied by their owning public boundaries; this package never infers it.
package growthcontent

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

type Status string

const (
	StatusDraft      Status = "draft"
	StatusSubmitted  Status = "submitted"
	StatusApproved   Status = "approved"
	StatusRejected   Status = "rejected"
	StatusScheduled  Status = "scheduled"
	StatusPublished  Status = "published"
	StatusUnpublished Status = "unpublished"
	StatusRetired    Status = "retired"
	StatusCancelled  Status = "cancelled"
)

var (
	ErrNotFound = errors.New("published content not found")
	ErrInvalid  = errors.New("invalid growth content")
	)
	localePattern = regexp.MustCompile(`^[a-z]{2,3}(?:-[A-Z]{2})?// Package growthcontent contains deterministic, fail-closed public content
// resolution primitives. Catalog and market configuration eligibility must be
// supplied by their owning public boundaries; this package never infers it.
package growthcontent

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

type Status string

const (
	StatusDraft      Status = "draft"
	StatusSubmitted  Status = "submitted"
	StatusApproved   Status = "approved"
	StatusRejected   Status = "rejected"
	StatusScheduled  Status = "scheduled"
	StatusPublished  Status = "published"
	StatusUnpublished Status = "unpublished"
	StatusRetired    Status = "retired"
	StatusCancelled  Status = "cancelled"
)

var (
	ErrNotFound = errors.New("published content not found")
	ErrInvalid  = errors.New("invalid growth content")
	)
)

type Key struct {
	Market  string
	Locale  string
	Service string
	Region  string
}

type Page struct {
	Key
	Version       int
	ServiceSlug   string
	RegionSlug    string
	Title         string
	Description   string
	StructuredData json.RawMessage
	Body          string
	Status        Status
	PublishedAt   time.Time
	ScheduledFor  time.Time
	MarketEnabled bool
	LocaleEnabled bool
	ServiceVisible bool
	RegionEnabled bool
}

// Eligible is deliberately strict: public visibility requires the exact
// configured market, locale, service and region to be enabled.
func (p Page) Eligible(now time.Time) bool {
	return p.Status == StatusPublished &&
		!p.PublishedAt.IsZero() && !p.PublishedAt.After(now) &&
		p.ScheduledFor.IsZero() &&
		p.MarketEnabled && p.LocaleEnabled && p.ServiceVisible && p.RegionEnabled
}

func Validate(p Page) error {
	if !marketPattern.MatchString(p.Market) || !localePattern.MatchString(p.Locale) || p.Service == "" || p.Region == "" ||
		p.Version < 1 || !slugPattern.MatchString(p.ServiceSlug) || !slugPattern.MatchString(p.RegionSlug) ||
		len(strings.TrimSpace(p.Title)) == 0 || len(p.Title) > 160 ||
		len(strings.TrimSpace(p.Description)) == 0 || len(p.Description) > 320 ||
		len(strings.TrimSpace(p.Body)) < 200 || len(strings.Fields(p.Body)) < 40 || len(p.Body) > 50000 {
		return ErrInvalid
	}
	if len(p.StructuredData) > 0 {
		if !json.Valid(p.StructuredData) { return ErrInvalid }
		var object map[string]any
		if err := json.Unmarshal(p.StructuredData, &object); err != nil || object == nil { return ErrInvalid }
	}
	return nil
}

// Resolve performs exact tuple matching and never falls back to another
// market, locale, service or region.
func Resolve(pages []Page, key Key, now time.Time) (Page, error) {
	var found *Page
	for i := range pages {
		p := &pages[i]
		if p.Key != key || !p.Eligible(now) {
			continue
		}
		if found != nil {
			return Page{}, fmt.Errorf("%w: multiple live versions", ErrInvalid)
		}
		found = p
	}
	if found == nil {
		return Page{}, ErrNotFound
	}
	if err := Validate(*found); err != nil {
		return Page{}, err
	}
	return *found, nil
}

// CanonicalURL uses only an explicitly configured origin. Request Host,
// query parameters and fragments are never incorporated.
func CanonicalURL(origin string, p Page, now time.Time) (string, error) {
	if err := Validate(p); err != nil || !p.Eligible(now) {
		return "", ErrInvalid
	}
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", ErrInvalid
	}
	u.Path = "/" + p.Market + "/" + p.Locale + "/services/" + p.ServiceSlug + "/" + p.RegionSlug
	u.RawPath = ""
	return u.String(), nil
}

// Alternates returns only eligible translations for the same market, service
// and region. Locale fallback and cross-market alternates are forbidden.
func Alternates(pages []Page, target Page, now time.Time) []Page {
	out := make([]Page, 0)
	if !target.Eligible(now) || Validate(target) != nil {
		return out
	}
	for _, p := range pages {
		if p.Market == target.Market && p.Service == target.Service &&
			p.Region == target.Region && p.Eligible(now) && Validate(p) == nil {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Locale < out[j].Locale })
	return out
}

// Sitemap returns unique, eligible canonical URLs in deterministic order.
func Sitemap(origin string, pages []Page, now time.Time) ([]string, error) {
	urls := make([]string, 0, len(pages))
	seen := make(map[string]Page, len(pages))
	for _, p := range pages {
		if !p.Eligible(now) {
			continue
		}
		u, err := CanonicalURL(origin, p, now)
		if err != nil {
			return nil, err
		}
		if prior, ok := seen[u]; ok {
			if prior.Key != p.Key || prior.Version != p.Version || prior.ServiceSlug != p.ServiceSlug ||
				prior.RegionSlug != p.RegionSlug || prior.Title != p.Title || prior.Description != p.Description ||
				prior.Body != p.Body || !bytes.Equal(prior.StructuredData, p.StructuredData) ||
				!prior.PublishedAt.Equal(p.PublishedAt) {
				return nil, fmt.Errorf("%w: conflicting content versions share a canonical URL", ErrInvalid)
			}
			continue
		}
		seen[u] = p
		urls = append(urls, u)
	}
	sort.Strings(urls)
	return urls, nil
}

type Alternate struct {
	Locale string
	URL    string
}

type Metadata struct {
	Title          string
	Description    string
	Canonical      string
	Alternates     []Alternate
	StructuredData json.RawMessage
}

// BuildMetadata derives canonical and locale-alternate metadata exclusively
// from the same eligible immutable page version.
func BuildMetadata(origin string, page Page, pages []Page, now time.Time) (Metadata, error) {
	if !page.Eligible(now) {
		return Metadata{}, ErrNotFound
	}
	canonical, err := CanonicalURL(origin, page, now)
	if err != nil {
		return Metadata{}, err
	}
	alternates := Alternates(pages, page, now)
	out := Metadata{
		Title: page.Title, Description: page.Description, Canonical: canonical,
		Alternates: make([]Alternate, 0, len(alternates)),
		StructuredData: append(json.RawMessage(nil), page.StructuredData...),
	}
	for _, alternate := range alternates {
		u, err := CanonicalURL(origin, alternate, now)
		if err != nil {
			return Metadata{}, err
		}
		out.Alternates = append(out.Alternates, Alternate{Locale: alternate.Locale, URL: u})
	}
	return out, nil
}
