package growthcontent

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"time"
)

const PublicCacheControl = "public, max-age=0, must-revalidate"

var publicIdentifierPattern = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._:-]{0,119}$")

type PublicContentRepository interface {
	// ResolvePublic must perform exact-key lookup, recheck current catalog and
	// market eligibility, and fail closed if more than one tenant can publish
	// the same public key.
	ResolvePublic(context.Context, Key, string, string, time.Time) (Version, error)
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
		!localePattern.MatchString(key.Locale) || !publicIdentifierPattern.MatchString(key.Service) ||
		!publicIdentifierPattern.MatchString(key.Region) || !slugPattern.MatchString(serviceSlug) ||
		!slugPattern.MatchString(regionSlug) {
		return PublicPage{}, ErrInvalid
	}
	now := time.Now().UTC()
	if r.Now != nil {
		now = r.Now().UTC()
	}
	version, err := r.Repository.ResolvePublic(ctx, key, serviceSlug, regionSlug, now)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return PublicPage{}, ErrNotFound
		}
		return PublicPage{}, err
	}
	return publicPageFromVersion(version, now, &key, serviceSlug, regionSlug)
}

