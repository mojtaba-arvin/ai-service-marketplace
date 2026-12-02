package growthcontent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const PublicCacheControl = "public, max-age=0, must-revalidate"

type PublicContentRepository interface {
	// ResolvePublic must perform exact-key lookup, recheck current catalog and
	// market eligibility, and fail closed if more than one tenant can publish
	// the same public key.
	ResolvePublic(context.Context, Key, string, string, time.Time) (Page, error)
}

type PublicPage struct {
	VersionID      string          `json:"version_id"`
	Key            Key             `json:"key"`
	Version        int             `json:"version"`
	ServiceSlug    string          `json:"service_slug"`
	RegionSlug     string          `json:"region_slug"`
	Title          string          `json:"title"`
	Description    string          `json:"description"`
	StructuredData json.RawMessage `json:"structured_data,omitempty"`
	Body           string          `json:"body"`
	PublishedAt    time.Time       `json:"published_at"`
	ContentDigest  string          `json:"content_digest"`
	ETag           string          `json:"-"`
	CacheControl   string          `json:"-"`
}

type PublicResolver struct {
	Repository PublicContentRepository
	Now        func() time.Time
}

func (r PublicResolver) Resolve(ctx context.Context, key Key, serviceSlug, regionSlug string) (PublicPage, error) {
	if r.Repository == nil || !marketPattern.MatchString(key.Market) ||
		!localePattern.MatchString(key.Locale) || strings.TrimSpace(key.Service) == "" ||
		strings.TrimSpace(key.Region) == "" || !slugPattern.MatchString(serviceSlug) ||
		!slugPattern.MatchString(regionSlug) {
		return PublicPage{}, ErrInvalid
	}
	now := time.Now().UTC()
	if r.Now != nil {
		now = r.Now().UTC()
	}
	page, err := r.Repository.ResolvePublic(ctx, key, serviceSlug, regionSlug, now)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return PublicPage{}, ErrNotFound
		}
		return PublicPage{}, err
	}
	if page.Key != key || page.ServiceSlug != serviceSlug || page.RegionSlug != regionSlug ||
		!page.Eligible(now) {
		return PublicPage{}, ErrNotFound
	}
	if err = Validate(page); err != nil {
		return PublicPage{}, err
	}
	digestInput := struct {
		Key            Key             `json:"key"`
		Version        int             `json:"version"`
		ServiceSlug    string          `json:"service_slug"`
		RegionSlug     string          `json:"region_slug"`
		Title          string          `json:"title"`
		Description    string          `json:"description"`
		StructuredData json.RawMessage `json:"structured_data,omitempty"`
		Body           string          `json:"body"`
		PublishedAt    time.Time       `json:"published_at"`
	}{
		Key: page.Key, Version: page.Version, ServiceSlug: page.ServiceSlug,
		RegionSlug: page.RegionSlug, Title: page.Title, Description: page.Description,
		StructuredData: page.StructuredData, Body: page.Body, PublishedAt: page.PublishedAt.UTC(),
	}
	raw, err := json.Marshal(digestInput)
	if err != nil {
		return PublicPage{}, ErrInvalid
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	return PublicPage{
		VersionID: pageID(page), Key: page.Key, Version: page.Version,
		ServiceSlug: page.ServiceSlug, RegionSlug: page.RegionSlug,
		Title: page.Title, Description: page.Description,
		StructuredData: append(json.RawMessage(nil), page.StructuredData...),
		Body: page.Body, PublishedAt: page.PublishedAt.UTC(),
		ContentDigest: digest, ETag: "\"" + digest + "\"",
		CacheControl: PublicCacheControl,
	}, nil
}

// The public representation intentionally omits tenant, author, reviewer,
// publisher, approval and AI-provenance metadata.
func pageID(page Page) string {
	// Page has no public database identifier; the immutable tuple and version
	// are sufficient as a stable public version identity.
	sum := sha256.Sum256([]byte(page.Market + "\x00" + page.Locale + "\x00" + page.Service +
		"\x00" + page.Region + "\x00" + string(rune(page.Version))))
	return hex.EncodeToString(sum[:])
}
